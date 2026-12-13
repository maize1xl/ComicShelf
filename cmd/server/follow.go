package main

import (
	"comicshelf/internal/db"
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Recheck authorization on every refresh, including after role changes and series merges.
const followFrom = ` FROM series_follows f
 JOIN users u ON u.id=f.user_id AND u.enabled
 JOIN shelf_series t ON t.id=f.series_id AND t.merged_into IS NULL
 JOIN shelf_editions e ON e.id=f.edition_id AND e.series_id=t.id
 LEFT JOIN edition_metadata em ON em.edition_id=e.id
 WHERE (u.is_admin OR u.role='admin' OR EXISTS(SELECT FROM user_library_access a WHERE a.user_id=u.id AND a.root_id=t.root_id))`
const followOwned = `coalesce((SELECT jsonb_agg(jsonb_build_object('Kind',b.kind,'Number',b.number)) FROM shelf_books b WHERE b.edition_id=e.id AND EXISTS(SELECT FROM sources s WHERE s.book_id=b.id AND NOT s.missing AND s.issue='' AND (s.page_count>0 OR s.format='EPUB' AND jsonb_array_length(s.entries)>0))),'[]')`
const followLanguage = `coalesce(em.language,case when e.language in ('zh-Hans','zh-Hant','ja','multi','other') then e.language else 'unknown' end)`
const activeMatch = ` FROM follow_matches m JOIN pt_items i ON i.id=m.item_id AND i.title=m.title JOIN pt_feeds pf ON pf.id=i.feed_id AND pf.enabled LEFT JOIN pt_sites ps ON ps.id=pf.site_id WHERE (pf.site_id IS NULL OR ps.enabled) AND m.follow_id=f.id`

type followTarget struct {
	ID, User, Language string
	Names              []string
	Owned              []releaseNumber
}
type followIndex map[string][]followTarget

func loadFollowIndex(ctx context.Context, tx pgx.Tx, feed string) (followIndex, error) {
	rows, err := tx.Query(ctx, `SELECT f.id::text,u.id::text,`+followLanguage+`,array[t.title,t.chinese_title]||t.aliases,`+followOwned+followFrom+` AND f.enabled AND EXISTS(SELECT FROM pt_feeds pf LEFT JOIN pt_sites ps ON ps.id=pf.site_id WHERE pf.id=$1::uuid AND pf.enabled AND (ps.id IS NULL OR ps.enabled))`, feed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := followIndex{}
	for rows.Next() {
		var t followTarget
		if err = rows.Scan(&t.ID, &t.User, &t.Language, &t.Names, &t.Owned); err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, name := range t.Names {
			for _, variant := range searchVariants(name) {
				k := followKey(variant)
				if k != "" && !seen[k] {
					idx[k] = append(idx[k], t)
					seen[k] = true
				}
			}
		}
	}
	return idx, rows.Err()
}
func (idx followIndex) record(ctx context.Context, tx pgx.Tx, item, title, language string) error {
	if len(idx) == 0 {
		return nil
	}
	name, r := parseRelease(title)
	for _, t := range idx[name] {
		if language != "unknown" && t.Language != "unknown" && language != t.Language || !r.needed(t.Owned) {
			continue
		}
		// Keep alternative sources available, but notify once per numbered release and language.
		_, err := tx.Exec(ctx, `WITH added AS (
 INSERT INTO follow_matches(follow_id,item_id,title,kind,number,language)
 SELECT $1::uuid,$2::uuid,$3,$4,$5,$6 WHERE NOT EXISTS(SELECT FROM pt_downloads d JOIN pt_download_requests q ON q.download_id=d.id WHERE d.item_id=$2::uuid AND q.user_id=$7::uuid)
 ON CONFLICT DO NOTHING RETURNING follow_id)
 INSERT INTO user_notices(user_id,kind,title,message,target_id,event_key)
 SELECT $7::uuid,'follow','追更发现新资源',$3,$2::uuid,'follow:'||follow_id::text||':'||$4||':'||$5||':'||$6 FROM added ON CONFLICT DO NOTHING`, t.ID, item, title, r.Kind, r.Number, language, t.User)
		if err != nil {
			return err
		}
	}
	return nil
}

func (a api) followRoutes(g *gin.RouterGroup) {
	g.GET("/personal/follows", a.followHandler)
	g.GET("/personal/follows/:id/gaps", a.gapSearch)
	g.PUT("/personal/follows/:id", a.followHandler)
	g.DELETE("/personal/follows/:id", a.followHandler)
}
func (a api) followHandler(c *gin.Context) {
	if c.GetBool("token") {
		fail(c, 403, "追更需要账号登录")
		return
	}
	id := c.Param("id")
	if c.Request.Method == "GET" {
		id = c.Query("series")
	}
	if id != "" && !a.allowObject(c, "series", id) {
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	if c.Request.Method == "GET" {
		rows, err := a.pool.Query(c.Request.Context(), `SELECT t.id::text AS series_id,coalesce(nullif(t.chinese_title,''),t.title) AS title,e.id::text AS edition_id,e.name AS edition,e.publisher,`+followLanguage+` AS language,f.enabled,(`+followOwned+`)::text AS owned,
 coalesce((SELECT jsonb_agg(x) FROM (SELECT i.id::text AS id,i.title,m.kind,m.number,m.language,EXISTS(SELECT FROM pt_downloads d JOIN pt_download_requests q ON q.download_id=d.id WHERE d.item_id=i.id AND q.user_id=f.user_id) AS requested`+activeMatch+` ORDER BY m.created_at DESC,i.id LIMIT 50) x),'[]') AS matches`+followFrom+` AND f.user_id=$1 AND ($2='' OR t.id=nullif($2,'')::uuid) AND (SELECT enabled FROM pt_settings) AND `+scopeSQL(c, "t.root_id")+` ORDER BY f.since DESC`, user, id)
		if failed(c, err) {
			return
		}
		out, err := pgx.CollectRows(rows, pgx.RowToMap)
		if failed(c, err) {
			return
		}
		for _, row := range out {
			var owned []releaseNumber
			if failed(c, json.Unmarshal([]byte(row["owned"].(string)), &owned)) {
				return
			}
			delete(row, "owned")
			row["gaps"] = missingNumbers(owned).labels()
			if matches, ok := row["matches"].([]any); ok {
				keep := matches[:0]
				for _, v := range matches {
					m := v.(map[string]any)
					r := releaseNumber{m["kind"].(string), m["number"].(string)}
					if m["requested"] == true || r.needed(owned) {
						keep = append(keep, v)
					}
				}
				row["matches"] = keep
			}
		}
		c.JSON(200, out)
		return
	}
	a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
		if c.Request.Method == "DELETE" {
			_, err := conn.Exec(ctx, `DELETE FROM series_follows WHERE user_id=$1 AND series_id=$2::uuid`, user, id)
			if !failed(c, err) {
				c.Status(204)
			}
			return
		}
		var in struct {
			Edition string `json:"edition_id"`
			Enabled *bool  `json:"enabled"`
		}
		if c.ShouldBindJSON(&in) != nil || in.Enabled == nil || !validUUID(in.Edition) {
			fail(c, 400, "请选择追更版本及状态")
			return
		}
		tag, err := conn.Exec(ctx, `INSERT INTO series_follows(user_id,series_id,edition_id,enabled)
 SELECT $1,t.id,e.id,$4 FROM shelf_series t JOIN shelf_editions e ON e.series_id=t.id WHERE t.id=$2::uuid AND e.id=$3::uuid AND t.merged_into IS NULL
 ON CONFLICT(user_id,series_id) DO UPDATE SET enabled=excluded.enabled,since=CASE WHEN excluded.enabled AND NOT series_follows.enabled THEN now() ELSE series_follows.since END WHERE series_follows.edition_id=excluded.edition_id`, user, id, in.Edition, *in.Enabled)
		if failed(c, err) {
			return
		}
		if tag.RowsAffected() == 0 {
			fail(c, 409, "版本不可用，切换版本请先取消原追更")
			return
		}
		c.Status(204)
	})
}
