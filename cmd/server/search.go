package main

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/longbridgeapp/opencc"
	"golang.org/x/text/unicode/norm"
	"strings"
	"sync"
	"time"
)

var searchConverters struct {
	sync.Mutex
	initialized bool
	converters  []*opencc.OpenCC
}

func searchVariants(raw string) []string {
	raw = strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(raw))), " ")
	if raw == "" {
		return []string{}
	}
	searchConverters.Lock()
	defer searchConverters.Unlock()
	if !searchConverters.initialized {
		for _, config := range []string{"t2s", "s2t", "s2tw"} {
			if cc, e := opencc.New(config); e == nil {
				searchConverters.converters = append(searchConverters.converters, cc)
			}
		}
		searchConverters.initialized = true
	}
	out := []string{raw}
	seen := map[string]bool{raw: true}
	for _, cc := range searchConverters.converters {
		if value, e := cc.Convert(raw); e == nil && !seen[value] {
			out = append(out, value)
			seen[value] = true
		}
	}
	return out
}

func (a api) search(g *gin.RouterGroup) {
	g.GET("/search/capabilities", func(c *gin.Context) {
		available, enabled, feeds := false, false, false
		if !c.GetBool("token") {
			if failed(c, a.pool.QueryRow(c.Request.Context(), `SELECT enabled,enabled AND EXISTS(SELECT FROM pt_sites WHERE enabled AND search_kind='torznab' AND search_url<>''),enabled AND EXISTS(SELECT FROM pt_feeds f LEFT JOIN pt_sites s ON s.id=f.site_id WHERE f.enabled AND (f.site_id IS NULL OR s.enabled)) FROM pt_settings`).Scan(&enabled, &available, &feeds)) {
				return
			}
		}
		c.JSON(200, gin.H{"pt": available || feeds, "pt_enabled": enabled, "follow_feeds": feeds, "live_search": available})
	})
	g.GET("/search", func(c *gin.Context) {
		raw := strings.TrimSpace(c.Query("q"))
		if len([]rune(raw)) > 200 {
			fail(c, 400, "搜索词最多200字")
			return
		}
		terms := searchVariants(raw)
		if len(terms) == 0 {
			c.JSON(200, gin.H{"items": []any{}, "total": 0})
			return
		}
		where := ` WHERE t.merged_into IS NULL AND EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN sources s ON s.book_id=b.id WHERE e.series_id=t.id AND NOT s.missing) AND ` + scopeSQL(c, "t.root_id") + ` AND EXISTS(SELECT FROM unnest($1::text[]) term WHERE strpos(lower(normalize(t.title||' '||t.chinese_title||' '||t.author||' '||array_to_string(t.aliases,' ')||' '||array_to_string(t.tags,' '),NFKC)),term)>0 OR EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN sources s ON s.book_id=b.id WHERE e.series_id=t.id AND NOT s.missing AND strpos(lower(normalize(s.relative_path,NFKC)),term)>0))`
		language, rating := c.Query("language"), c.Query("rating")
		if language != "" && !validLanguage(language) || rating != "" && !validRating(rating) {
			fail(c, 400, "筛选条件无效")
			return
		}
		where += ` AND ($2='' OR EXISTS(SELECT FROM shelf_editions e LEFT JOIN edition_metadata em ON em.edition_id=e.id WHERE e.series_id=t.id AND coalesce(em.language,'unknown')=$2 AND EXISTS(SELECT FROM shelf_books b JOIN sources s ON s.book_id=b.id WHERE b.edition_id=e.id AND NOT s.missing))) AND ($3='' OR coalesce((SELECT rating FROM series_metadata WHERE series_id=t.id),'unknown')=$3)`
		order := `t.updated_at DESC,t.id`
		switch c.Query("sort") {
		case "", "updated":
		case "title":
			order = `coalesce(nullif(t.chinese_title,''),t.title),t.id`
		default:
			fail(c, 400, "排序方式无效")
			return
		}
		page := pageNumber(c, "page")
		var total int
		if failed(c, a.pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM shelf_series t`+where, terms, language, rating).Scan(&total)) {
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), shelfSelect+where+` ORDER BY `+order+` LIMIT 30 OFFSET $4`, terms, language, rating, (page-1)*30)
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, gin.H{"items": items, "total": total, "page": page})
		}
	})
	g.GET("/search/pt", func(c *gin.Context) {
		// All signed-in users may search; API token scopes remain separate.
		if c.GetBool("token") {
			fail(c, 403, "需要PT搜索权限")
			return
		}
		raw := strings.TrimSpace(c.Query("q"))
		if len([]rune(raw)) < 1 || len([]rune(raw)) > 200 {
			fail(c, 400, "搜索词需为1至200字")
			return
		}
		a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, s ptConfig) {
			if !s.Enabled {
				c.JSON(200, gin.H{"items": []any{}, "sources": []any{}, "enabled": false})
				return
			}
			terms := searchVariants(raw)
			rows, e := conn.Query(ctx, `SELECT i.id::text,i.title,i.size_bytes,i.published,f.name AS source,'rss_history' AS origin FROM pt_items i JOIN pt_feeds f ON f.id=i.feed_id LEFT JOIN pt_sites s ON s.id=f.site_id WHERE f.enabled AND (f.site_id IS NULL OR s.enabled) AND EXISTS(SELECT FROM unnest($1::text[]) term WHERE strpos(lower(normalize(i.title,NFKC)),term)>0) ORDER BY i.created_at DESC LIMIT 100`, terms)
			if failed(c, e) {
				return
			}
			items, e := pgx.CollectRows(rows, pgx.RowToMap)
			if failed(c, e) {
				return
			}
			type source struct{ ID, Name, URL string }
			rs, e := conn.Query(ctx, `SELECT id::text,name,search_url FROM pt_sites WHERE enabled AND search_kind='torznab' AND search_url<>'' ORDER BY created_at LIMIT 10`)
			if failed(c, e) {
				return
			}
			sources, e := pgx.CollectRows(rs, func(row pgx.CollectableRow) (source, error) {
				var s source
				e := row.Scan(&s.ID, &s.Name, &s.URL)
				return s, e
			})
			if failed(c, e) {
				return
			}
			type result struct {
				source  source
				entries []ptEntry
				err     error
			}
			results := make(chan result, len(sources))
			for _, src := range sources {
				client := siteClient(ctx, conn, src.ID)
				go func(src source) {
					budget, cancel := context.WithTimeout(ctx, 6*time.Second)
					defer cancel()
					entries, err := ptFetchWithClient(budget, client, src.URL, "torznab", raw)
					results <- result{src, entries, err}
				}(src)
			}
			statuses := []gin.H{}
			for range sources {
				got := <-results
				state := "ok"
				if got.err != nil {
					state = "unavailable"
				}
				note := ""
				if got.err != nil {
					note = "搜索接口暂时不可用，请检查连接、凭据或站点状态"
				}
				if _, e := conn.Exec(ctx, `UPDATE pt_sites SET last_checked_at=now(),last_error=$2 WHERE id=$1::uuid`, got.source.ID, note); failed(c, e) {
					return
				}
				statuses = append(statuses, gin.H{"id": got.source.ID, "name": got.source.Name, "status": state})
				for _, v := range got.entries {
					var id string
					e := conn.QueryRow(ctx, `INSERT INTO pt_items(site_id,external_key,title,download_url,size_bytes,published) VALUES($1::uuid,$2,$3,$4,$5,$6) ON CONFLICT(site_id,external_key) WHERE site_id IS NOT NULL DO UPDATE SET title=EXCLUDED.title,download_url=EXCLUDED.download_url,size_bytes=EXCLUDED.size_bytes,published=EXCLUDED.published RETURNING id::text`, got.source.ID, v.Key, v.Title, v.URL, v.Size, v.Published).Scan(&id)
					if failed(c, e) {
						return
					}
					items = append(items, map[string]any{"id": id, "title": v.Title, "size_bytes": v.Size, "published": v.Published, "source": got.source.Name, "site_id": got.source.ID, "origin": "live", "requires_selection": true})
				}
			}
			for _, item := range items {
				if title, ok := item["title"].(string); ok {
					item["language"] = ptLanguage(title)
				}
			}
			c.JSON(200, gin.H{"items": items, "sources": statuses, "enabled": len(sources) > 0 || len(items) > 0})
		})
	})
}
