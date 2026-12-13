package main

import (
	"comicshelf/internal/db"
	"context"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Reuse this lookup at confirmation time. A previously displayed offer is never proof of eligibility.
func gapOffers(c *gin.Context, ctx context.Context, conn *pgxpool.Conn, series, item string) ([]gin.H, bool) {
	user := c.MustGet("admin").(db.AdminRow).ID
	var names []string
	var language string
	var owned []releaseNumber
	err := conn.QueryRow(ctx, `SELECT array[t.title,t.chinese_title]||t.aliases,`+followLanguage+`,`+followOwned+followFrom+` AND f.enabled AND f.user_id=$1 AND t.id=$2::uuid`, user, series).Scan(&names, &language, &owned)
	if err == pgx.ErrNoRows {
		fail(c, 409, "追更已暂停或版本不可用")
		return nil, false
	}
	if failed(c, err) {
		return nil, false
	}
	keys := map[string]bool{}
	var terms []string
	for _, name := range names {
		for _, v := range searchVariants(name) {
			k := followKey(v)
			if k != "" && !keys[k] {
				keys[k] = true
				terms = append(terms, k)
			}
		}
	}
	gaps := missingNumbers(owned)
	out := []gin.H{}
	if len(gaps) == 0 {
		return out, true
	}
	rows, err := conn.Query(ctx, `SELECT i.id::text,i.title,i.size_bytes,coalesce(pf.name,ps.name),pf.id IS NULL,coalesce(pf.rules,'{}'::jsonb),q.user_id IS NOT NULL
 FROM pt_items i LEFT JOIN pt_feeds pf ON pf.id=i.feed_id LEFT JOIN pt_sites ps ON ps.id=coalesce(i.site_id,pf.site_id)
 LEFT JOIN pt_downloads d ON d.item_id=i.id LEFT JOIN pt_download_requests q ON q.download_id=d.id AND q.user_id=$1
 WHERE d.state IS DISTINCT FROM 'ignored' AND (q.user_id IS NOT NULL OR (pf.enabled AND (pf.site_id IS NULL OR ps.enabled)) OR (i.site_id IS NOT NULL AND ps.enabled AND ps.search_kind='torznab' AND ps.search_url<>''))
 AND EXISTS(SELECT FROM unnest($2::text[]) term WHERE strpos(regexp_replace(lower(normalize(i.title,NFKC)),'[[:space:]]','','g'),term)>0)
 AND ($3='' OR i.id=nullif($3,'')::uuid OR q.user_id IS NOT NULL) ORDER BY (q.user_id IS NOT NULL) DESC,i.created_at DESC`, user, terms, item)
	if failed(c, err) {
		return nil, false
	}
	defer rows.Close()
	pending := append([]releaseNumber{}, owned...)
	var remaining gapsByKind
	for rows.Next() {
		var id, title, source string
		var size int64
		var site, requested bool
		var rules ptRules
		if failed(c, rows.Scan(&id, &title, &size, &source, &site, &rules, &requested)) {
			return nil, false
		}
		name, r := parseRelease(title)
		if !keys[name] || gaps.fills(r) == "" {
			continue
		}
		match, lang, _ := ptRuleDecision(rules, ptEntry{Title: title, Size: size})
		if lang != "unknown" && language != "unknown" && lang != language {
			continue
		}
		if requested {
			pending = append(pending, r)
			continue
		}
		if !match {
			continue
		}
		if remaining == nil {
			remaining = missingNumbers(pending)
		}
		fill := remaining.fills(r)
		if fill == "" {
			continue
		}
		out = append(out, gin.H{"id": id, "title": title, "kind": r.Kind, "number": r.Number, "language": lang, "fills": fill, "source": source, "site": site, "size_bytes": size})
		if len(out) >= 100 {
			break
		}
	}
	if failed(c, rows.Err()) {
		return nil, false
	}
	return out, true
}
func (a api) gapSearch(c *gin.Context) {
	if c.GetBool("token") {
		fail(c, 403, "补缺需要账号登录")
		return
	}
	id := c.Param("id")
	if !a.allowObject(c, "series", id) {
		return
	}
	a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
		if offers, ok := gapOffers(c, ctx, conn, id, ""); ok {
			c.JSON(200, offers)
		}
	})
}
