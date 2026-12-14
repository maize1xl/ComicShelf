package main

import (
	"errors"
	"slices"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type progress struct {
	Source       string  `json:"source"`
	MediaVersion int64   `json:"media_version"`
	Page         int     `json:"page"`
	Offset       float64 `json:"offset"`
	Locator      string  `json:"locator"`
	Completed    bool    `json:"completed"`
	Mode         string  `json:"mode"`
	Direction    string  `json:"direction"`
	Fit          string  `json:"fit"`
	Revision     int64   `json:"revision"`
}

func (a api) reader(g *gin.RouterGroup) {
	a.personal(g)
	g.GET("/books/:id/reader", a.readBook)
	g.PUT("/books/:id/progress", a.saveProgress)
}
func (a api) readBook(c *gin.Context) {
	id := c.Param("id")
	source := c.Query("source")
	if !validUUID(id) || (source != "" && !validUUID(source)) {
		fail(c, 400, "无效的卷册或来源编号")
		return
	}
	ctx := c.Request.Context()
	rows, e := a.pool.Query(ctx, `SELECT b.id::text,b.number,b.kind,e.id::text AS edition_id,e.name AS edition,t.id::text AS series_id,coalesce(nullif(t.chinese_title,''),t.title) AS title,t.title AS original_title FROM shelf_books b JOIN shelf_editions e ON e.id=b.edition_id JOIN shelf_series t ON t.id=e.series_id WHERE b.id=$1::uuid`, id)
	if failed(c, e) {
		return
	}
	book, e := pgx.CollectOneRow(rows, pgx.RowToMap)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "卷册不存在")
		return
	}
	if failed(c, e) {
		return
	}
	prefs := defaultPreferences()
	e = a.pool.QueryRow(ctx, `SELECT mode,direction,fit,zoom,revision FROM reader_preferences WHERE user_id=$1`, c.MustGet("admin").(db.AdminRow).ID).Scan(&prefs.Mode, &prefs.Direction, &prefs.Fit, &prefs.Zoom, &prefs.Revision)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		failed(c, e)
		return
	}
	book["zoom"] = prefs.Zoom
	p := progress{Page: 1, Mode: prefs.Mode, Direction: prefs.Direction, Fit: prefs.Fit}
	e = a.pool.QueryRow(ctx, `SELECT source_id::text,media_version,page,offset_ratio,locator,completed,mode,direction,fit,revision FROM reading_progress WHERE user_id=$1 AND book_id=$2::uuid`, c.MustGet("admin").(db.AdminRow).ID, id).Scan(&p.Source, &p.MediaVersion, &p.Page, &p.Offset, &p.Locator, &p.Completed, &p.Mode, &p.Direction, &p.Fit, &p.Revision)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		failed(c, e)
		return
	}
	rows, e = a.pool.Query(ctx, `SELECT id::text,relative_path AS path,format,CASE WHEN format='EPUB' THEN jsonb_array_length(entries) ELSE page_count END AS total,media_version,missing,issue FROM shelf_sources WHERE book_id=$1::uuid ORDER BY relative_path,id`, id)
	if failed(c, e) {
		return
	}
	sources, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	readable := func(s map[string]any) bool {
		return !s["missing"].(bool) && s["issue"].(string) == "" && s["total"].(int32) > 0 && slices.Contains([]string{"ZIP", "RAR4", "RAR5", "7Z", "IMAGES", "PDF", "EPUB"}, s["format"].(string))
	}
	var selected map[string]any
	for _, s := range sources {
		if readable(s) && (s["id"] == source || source == "" && s["id"] == p.Source) {
			selected = s
			break
		}
	}
	if selected == nil && source == "" {
		for _, s := range sources {
			if readable(s) {
				selected = s
				break
			}
		}
	}
	if selected == nil {
		fail(c, 422, "该卷册没有可读来源，请检查文件或重新扫描")
		return
	}
	if selected["format"] == "EPUB" {
		var chapters []string
		e = a.pool.QueryRow(ctx, `SELECT entries FROM sources WHERE id=$1::uuid`, selected["id"]).Scan(&chapters)
		if failed(c, e) {
			return
		}
		book["chapters"] = chapters
	}
	rows, e = a.pool.Query(ctx, `SELECT b.id::text,b.number,b.kind FROM shelf_books b WHERE b.edition_id=$1::uuid AND EXISTS(SELECT FROM sources s WHERE s.book_id=b.id AND NOT s.missing AND s.issue='' AND (s.page_count>0 OR s.format='EPUB' AND jsonb_array_length(s.entries)>0)) ORDER BY b.position,b.number,b.id`, book["edition_id"])
	if failed(c, e) {
		return
	}
	siblings, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	for i, b := range siblings {
		if b["id"] == id {
			if i > 0 {
				book["previous"] = siblings[i-1]
			}
			if i+1 < len(siblings) {
				book["next"] = siblings[i+1]
			}
			break
		}
	}
	if bookmark := c.Query("bookmark"); bookmark != "" {
		if !validUUID(bookmark) {
			fail(c, 400, "无效书签")
			return
		}
		e = a.pool.QueryRow(ctx, `SELECT source_id::text,media_version,page,offset_ratio,locator FROM personal_bookmarks WHERE id=$1::uuid AND user_id=$2 AND book_id=$3::uuid`, bookmark, c.MustGet("admin").(db.AdminRow).ID, id).Scan(&p.Source, &p.MediaVersion, &p.Page, &p.Offset, &p.Locator)
		if errors.Is(e, pgx.ErrNoRows) {
			fail(c, 404, "书签不存在")
			return
		}
		if failed(c, e) {
			return
		}
		if p.Source != selected["id"] || p.MediaVersion != selected["media_version"] || p.Page > int(selected["total"].(int32)) {
			fail(c, 409, "书签来源已变化，请从作品详情重新阅读")
			return
		}
		p.Completed = false
	}
	book["sources"] = sources
	book["source"] = selected
	a.addPageTicket(c, book, selected)
	book["progress"] = p
	c.JSON(200, book)
}
func (a api) saveProgress(c *gin.Context) {
	var p progress
	id := c.Param("id")
	if !validUUID(id) || c.ShouldBindJSON(&p) != nil || !validUUID(p.Source) || p.Page < 1 || p.Offset < 0 || p.Offset > 1 || p.Revision < 0 || p.MediaVersion < 1 || !slices.Contains([]string{"single", "double", "continuous"}, p.Mode) || !slices.Contains([]string{"rtl", "ltr"}, p.Direction) || !slices.Contains([]string{"contain", "width", "original"}, p.Fit) {
		fail(c, 400, "无效的阅读进度")
		return
	}
	a.persistProgress(c, id, p, 200)
}
func (a api) persistProgress(c *gin.Context, id string, p progress, success int) {
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var total int
	var version int64
	var locator string
	e = tx.QueryRow(ctx, `SELECT CASE WHEN format='EPUB' THEN jsonb_array_length(entries) ELSE page_count END,media_version,CASE WHEN format='EPUB' THEN coalesce(entries->>($3::int-1),'') ELSE '' END FROM sources WHERE id=$1::uuid AND book_id=$2::uuid AND NOT missing AND issue='' FOR SHARE`, p.Source, id, p.Page).Scan(&total, &version, &locator)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "来源不存在或已不可读")
		return
	}
	if failed(c, e) {
		return
	}
	if version != p.MediaVersion {
		fail(c, 409, "来源内容已更新，请重新打开阅读器")
		return
	}
	if p.Page > total || p.Completed && p.Page != total {
		fail(c, 400, "进度超出有效页数")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	args := []any{user, id, p.Source, p.MediaVersion, p.Page, p.Offset, locator, p.Completed, p.Mode, p.Direction, p.Fit}
	var rev int64
	if p.Revision == 0 {
		e = tx.QueryRow(ctx, `INSERT INTO reading_progress(user_id,book_id,source_id,media_version,page,offset_ratio,locator,completed,mode,direction,fit) VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(user_id,book_id) DO NOTHING RETURNING revision`, args...).Scan(&rev)
	} else {
		e = tx.QueryRow(ctx, `UPDATE reading_progress SET source_id=$3::uuid,media_version=$4,page=$5,offset_ratio=$6,locator=$7,completed=$8,mode=$9,direction=$10,fit=$11,revision=revision+1,updated_at=now() WHERE user_id=$1 AND book_id=$2::uuid AND revision=$12 RETURNING revision`, append(args, p.Revision)...).Scan(&rev)
	}
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "其他设备已更新进度，请重新载入后继续")
		return
	}
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `UPDATE reading_progress SET state=CASE WHEN completed THEN 'completed' ELSE 'reading' END WHERE user_id=$1 AND book_id=$2::uuid`, user, id)
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `INSERT INTO reading_daily(user_id,book_id,day,page) VALUES($1,$2::uuid,(now() AT TIME ZONE 'Asia/Shanghai')::date,$3) ON CONFLICT(user_id,book_id,day) DO UPDATE SET page=excluded.page,last_read_at=now()`, user, id, p.Page)
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	if success == 0 {
		return
	} // The OPDS handler returns a progression document.
	if success == 204 {
		c.Status(204)
		return
	}
	c.JSON(200, gin.H{"revision": rev})
}
