package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type preferences struct {
	Mode      string `json:"mode"`
	Direction string `json:"direction"`
	Fit       string `json:"fit"`
	Zoom      int    `json:"zoom"`
	Revision  int64  `json:"revision"`
}

func defaultPreferences() preferences {
	return preferences{Mode: "single", Direction: "rtl", Fit: "width", Zoom: 100}
}
func (a api) personal(g *gin.RouterGroup) {
	g.GET("/personal", a.personalOverview)
	g.GET("/personal/items", a.personalItems)
	g.POST("/personal/records/delete", a.deletePersonalRecords)
	g.PUT("/personal/preferences", a.savePreferences)
	g.PUT("/personal/favorites/:id", a.favorite)
	g.PUT("/personal/books/:id/state", a.bookState)
	g.POST("/personal/lists", a.createList)
	g.PUT("/personal/lists/:id", a.changeList)
	g.POST("/personal/bookmarks", a.addBookmark)
	g.PUT("/personal/bookmarks/:id", a.changeBookmark)
}
func personalText(s string, n int) bool {
	return utf8.RuneCountInString(s) <= n && !strings.ContainsRune(s, 0)
}
func personalCTE(c *gin.Context) string {
	return `WITH visible_series AS(SELECT id FROM shelf_series WHERE ` + scopeSQL(c, "root_id") + `),visible_books AS(SELECT b.id FROM shelf_books b JOIN shelf_editions e ON e.id=b.edition_id WHERE e.series_id IN(SELECT id FROM visible_series)),reading_progress AS(SELECT * FROM reading_progress WHERE book_id IN(SELECT id FROM visible_books)),personal_favorites AS(SELECT * FROM personal_favorites WHERE series_id IN(SELECT id FROM visible_series)),personal_bookmarks AS(SELECT * FROM personal_bookmarks WHERE book_id IN(SELECT id FROM visible_books)),reading_daily AS(SELECT * FROM reading_daily WHERE book_id IN(SELECT id FROM visible_books)),personal_list_items AS(SELECT * FROM personal_list_items WHERE series_id IN(SELECT id FROM visible_series)) `
}
func (a api) personalOverview(c *gin.Context) {
	ctx := c.Request.Context()
	user := c.MustGet("admin").(db.AdminRow).ID
	p := defaultPreferences()
	e := a.pool.QueryRow(ctx, `SELECT mode,direction,fit,zoom,revision FROM reader_preferences WHERE user_id=$1`, user).Scan(&p.Mode, &p.Direction, &p.Fit, &p.Zoom, &p.Revision)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		failed(c, e)
		return
	}
	rows, e := a.pool.Query(ctx, personalCTE(c)+`SELECT
 (SELECT count(*) FROM reading_progress WHERE user_id=$1 AND state='reading') AS reading,
 (SELECT count(*) FROM reading_progress WHERE user_id=$1 AND state='completed') AS completed,
 (SELECT count(*) FROM visible_books)-(SELECT count(*) FROM reading_progress WHERE user_id=$1 AND state<>'unread') AS unread,
 (SELECT count(*) FROM personal_favorites WHERE user_id=$1) AS favorites,
 (SELECT count(*) FROM personal_bookmarks WHERE user_id=$1) AS bookmarks,
 (SELECT count(DISTINCT day) FROM reading_daily WHERE user_id=$1) AS active_days,
 (SELECT count(DISTINCT book_id) FROM reading_daily WHERE user_id=$1 AND day >= (now() AT TIME ZONE 'Asia/Shanghai')::date-29) AS recent_books`, user)
	if failed(c, e) {
		return
	}
	stats, e := pgx.CollectOneRow(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(ctx, personalCTE(c)+`SELECT l.id::text,l.name,l.revision,coalesce((SELECT jsonb_agg(i.series_id::text ORDER BY i.position,i.series_id) FROM personal_list_items i WHERE i.list_id=l.id),'[]'::jsonb) AS items FROM personal_lists l WHERE user_id=$1 ORDER BY updated_at DESC,id`, user)
	if failed(c, e) {
		return
	}
	lists, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(ctx, personalCTE(c)+`SELECT day::text,count(*) AS books FROM reading_daily WHERE user_id=$1 AND day >= (now() AT TIME ZONE 'Asia/Shanghai')::date-29 GROUP BY day ORDER BY day`, user)
	if failed(c, e) {
		return
	}
	activity, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(ctx, personalCTE(c)+`SELECT series_id::text FROM personal_favorites WHERE user_id=$1 ORDER BY created_at DESC`, user)
	if failed(c, e) {
		return
	}
	favorites, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if failed(c, e) {
		return
	}
	c.JSON(200, gin.H{"preferences": p, "stats": stats, "lists": lists, "activity": activity, "favorite_ids": favorites})
}

const personalBookSelect = `SELECT b.id::text AS book_id,t.id::text AS series_id,coalesce(nullif(t.chinese_title,''),t.title) AS title,t.title AS original_title,b.number,b.kind,
 coalesce(p.state,'unread') AS state,coalesce(p.page,1) AS page,coalesce(p.revision,0) AS revision,
 coalesce(s.id::text,'') AS source,coalesce(s.total,0) AS total,coalesce(s.media_version,0) AS media_version,
 coalesce(s.format,'') AS format,coalesce(s.readable,false) AS readable,p.updated_at,
 (SELECT count(*) FROM shelf_books sb JOIN shelf_editions se ON se.id=sb.edition_id WHERE se.series_id=t.id) AS series_books,
 (SELECT count(*) FROM reading_progress rp JOIN shelf_books sb ON sb.id=rp.book_id JOIN shelf_editions se ON se.id=sb.edition_id WHERE rp.user_id=$1 AND rp.state='completed' AND se.series_id=t.id) AS series_completed`
const personalBookJoin = ` FROM shelf_books b JOIN shelf_editions ed ON ed.id=b.edition_id JOIN shelf_series t ON t.id=ed.series_id
 LEFT JOIN reading_progress p ON p.book_id=b.id AND p.user_id=$1
 LEFT JOIN LATERAL (SELECT ss.id,ss.media_version,ss.format,CASE WHEN ss.format='EPUB' THEN jsonb_array_length(ss.entries) ELSE ss.page_count END AS total,
 (NOT ss.missing AND ss.issue='' AND (ss.page_count>0 OR ss.format='EPUB' AND jsonb_array_length(ss.entries)>0)) AS readable
 FROM sources ss WHERE ss.book_id=b.id ORDER BY (NOT ss.missing AND ss.issue='' AND (ss.page_count>0 OR ss.format='EPUB' AND jsonb_array_length(ss.entries)>0)) DESC,(ss.id=p.source_id) DESC NULLS LAST,ss.id LIMIT 1) s ON true`

func (a api) personalItems(c *gin.Context) {
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 || page > 100000 {
		fail(c, 400, "无效页码")
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if !personalText(q, 100) {
		fail(c, 400, "搜索词过长")
		return
	}
	kind := c.DefaultQuery("kind", "reading")
	date := c.Query("date")
	if date != "" {
		if _, e := time.Parse("2006-01-02", date); e != nil {
			fail(c, 400, "无效日期")
			return
		}
	}
	list := c.Query("list")
	if list != "" && !validUUID(list) {
		fail(c, 400, "无效书单")
		return
	}
	args := []any{user, "%" + q + "%"}
	search := ` AND (t.title ILIKE $2 OR t.chinese_title ILIKE $2 OR array_to_string(t.aliases,' ') ILIKE $2) AND ` + scopeSQL(c, "t.root_id")
	var query string
	switch kind {
	case "reading", "completed", "unread":
		args = append(args, kind)
		query = personalBookSelect + `,count(*) OVER() AS full_count` + personalBookJoin + ` WHERE t.merged_into IS NULL AND coalesce(p.state,'unread')=$3` + search + ` ORDER BY p.updated_at DESC NULLS LAST,t.title,b.position,b.id`
	case "favorites", "list":
		where := `EXISTS(SELECT FROM personal_favorites f WHERE f.user_id=$1 AND f.series_id=t.id)`
		order := `t.title,t.id`
		if kind == "list" {
			if list == "" {
				fail(c, 400, "请选择书单")
				return
			}
			args = append(args, list)
			where = `EXISTS(SELECT FROM personal_list_items i JOIN personal_lists l ON l.id=i.list_id WHERE l.user_id=$1 AND l.id=$3::uuid AND i.series_id=t.id)`
			order = `(SELECT i.position FROM personal_list_items i WHERE i.list_id=$3::uuid AND i.series_id=t.id),t.id`
		}
		query = `SELECT t.id::text AS series_id,coalesce(nullif(t.chinese_title,''),t.title) AS title,t.title AS original_title,count(*) OVER() AS full_count FROM shelf_series t WHERE ` + where + search + ` ORDER BY ` + order
	case "bookmarks":
		query = `SELECT m.id::text,m.book_id::text,m.source_id::text AS source,m.media_version,m.page,m.offset_ratio AS offset,m.note,m.created_at,t.id::text AS series_id,coalesce(nullif(t.chinese_title,''),t.title) AS title,t.title AS original_title,b.number,b.kind,(s.media_version=m.media_version AND NOT s.missing AND s.issue='') AS readable,count(*) OVER() AS full_count FROM personal_bookmarks m JOIN shelf_books b ON b.id=m.book_id JOIN shelf_editions ed ON ed.id=b.edition_id JOIN shelf_series t ON t.id=ed.series_id JOIN sources s ON s.id=m.source_id WHERE m.user_id=$1` + search + ` ORDER BY m.created_at DESC,m.id`
	case "history":
		args = append(args, date)
		query = personalBookSelect + `,h.day::text,h.page AS history_page,h.last_read_at,count(*) OVER() AS full_count` + personalBookJoin + ` JOIN reading_daily h ON h.book_id=b.id AND h.user_id=$1 WHERE ($3='' OR h.day::text=$3)` + search + ` ORDER BY h.last_read_at DESC,b.id`
	default:
		fail(c, 400, "未知分类")
		return
	}
	args = append(args, (page-1)*24)
	query += " LIMIT 24 OFFSET $" + strconv.Itoa(len(args))
	rows, e := a.pool.Query(ctx, query, args...)
	if failed(c, e) {
		return
	}
	items, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	var total any = 0
	if len(items) > 0 {
		total = items[0]["full_count"]
	}
	c.JSON(200, gin.H{"items": items, "total": total})
}
func (a api) deletePersonalRecords(c *gin.Context) {
	var v struct {
		Kind  string `json:"kind"`
		Items []struct {
			BookID     string `json:"book_id"`
			Revision   int64  `json:"revision"`
			Day        string `json:"day"`
			LastReadAt string `json:"last_read_at"`
		} `json:"items"`
	}
	if c.ShouldBindJSON(&v) != nil || !slices.Contains([]string{"reading", "completed", "history"}, v.Kind) || len(v.Items) < 1 || len(v.Items) > 24 {
		fail(c, 400, "请选择1至24条阅读记录")
		return
	}
	seen := map[string]bool{}
	for _, item := range v.Items {
		key := item.BookID
		if !validUUID(item.BookID) {
			fail(c, 400, "无效卷册")
			return
		}
		if v.Kind == "history" {
			if _, err := time.Parse("2006-01-02", item.Day); err != nil {
				fail(c, 400, "无效日期")
				return
			}
			if _, err := time.Parse(time.RFC3339Nano, item.LastReadAt); err != nil {
				fail(c, 400, "无效历史版本")
				return
			}
			key += "/" + item.Day
		} else if item.Revision < 1 {
			fail(c, 400, "无效进度版本")
			return
		}
		if seen[key] {
			fail(c, 400, "请勿重复选择记录")
			return
		}
		seen[key] = true
	}
	ctx := c.Request.Context()
	user := c.MustGet("admin").(db.AdminRow).ID
	tx, err := a.pool.Begin(ctx)
	if failed(c, err) {
		return
	}
	defer tx.Rollback(ctx)
	for _, item := range v.Items {
		query := `DELETE FROM reading_progress p USING shelf_books b,shelf_editions e,shelf_series t WHERE p.book_id=b.id AND b.edition_id=e.id AND e.series_id=t.id AND p.user_id=$1 AND p.book_id=$2::uuid AND p.revision=$3 AND p.state=$4 AND ` + scopeSQL(c, "t.root_id")
		args := []any{user, item.BookID, item.Revision, v.Kind}
		if v.Kind == "history" {
			query = `DELETE FROM reading_daily p USING shelf_books b,shelf_editions e,shelf_series t WHERE p.book_id=b.id AND b.edition_id=e.id AND e.series_id=t.id AND p.user_id=$1 AND p.book_id=$2::uuid AND p.day=$3::date AND p.last_read_at=$4::timestamptz AND ` + scopeSQL(c, "t.root_id")
			args = []any{user, item.BookID, item.Day, item.LastReadAt}
		}
		result, err := tx.Exec(ctx, query, args...)
		if failed(c, err) {
			return
		}
		if result.RowsAffected() != 1 {
			fail(c, 409, "记录已更新、已删除或无权访问，请刷新后重新选择；本批次未删除任何记录")
			return
		}
	}
	if failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(200, gin.H{"deleted": len(v.Items)})
}

func (a api) savePreferences(c *gin.Context) {
	var p preferences
	if c.ShouldBindJSON(&p) != nil || p.Revision < 0 || p.Zoom < 50 || p.Zoom > 200 || !slices.Contains([]string{"single", "double", "continuous"}, p.Mode) || !slices.Contains([]string{"rtl", "ltr"}, p.Direction) || !slices.Contains([]string{"width", "contain", "original"}, p.Fit) {
		fail(c, 400, "无效的阅读偏好")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	e := a.pool.QueryRow(c.Request.Context(), `INSERT INTO reader_preferences(user_id,mode,direction,fit,zoom) SELECT $1,$2,$3,$4,$5 WHERE $6::bigint=0 ON CONFLICT(user_id) DO NOTHING RETURNING revision`, user, p.Mode, p.Direction, p.Fit, p.Zoom, p.Revision).Scan(&p.Revision)
	if errors.Is(e, pgx.ErrNoRows) && p.Revision > 0 {
		e = a.pool.QueryRow(c.Request.Context(), `UPDATE reader_preferences SET mode=$2,direction=$3,fit=$4,zoom=$5,revision=revision+1 WHERE user_id=$1 AND revision=$6 RETURNING revision`, user, p.Mode, p.Direction, p.Fit, p.Zoom, p.Revision).Scan(&p.Revision)
	}
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "偏好已在其他页面更新，请刷新后再保存")
		return
	}
	if failed(c, e) {
		return
	}
	c.JSON(200, p)
}
func (a api) favorite(c *gin.Context) {
	var v struct {
		Favorite bool `json:"favorite"`
	}
	id := c.Param("id")
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil {
		fail(c, 400, "无效收藏")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	if v.Favorite {
		r, e := a.pool.Exec(ctx, `INSERT INTO personal_favorites(user_id,series_id) SELECT $1,id FROM shelf_series WHERE id=$2::uuid ON CONFLICT DO NOTHING`, user, id)
		if failed(c, e) {
			return
		}
		if r.RowsAffected() == 0 {
			var exists bool
			e = a.pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM shelf_series WHERE id=$1::uuid)`, id).Scan(&exists)
			if failed(c, e) {
				return
			}
			if !exists {
				fail(c, 404, "作品不存在")
				return
			}
		}
	} else {
		_, e := a.pool.Exec(ctx, `DELETE FROM personal_favorites WHERE user_id=$1 AND series_id=$2::uuid`, user, id)
		if failed(c, e) {
			return
		}
	}
	c.JSON(200, gin.H{"favorite": v.Favorite})
}
func (a api) bookState(c *gin.Context) {
	var v struct {
		State    string `json:"state"`
		Revision int64  `json:"revision"`
	}
	id := c.Param("id")
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil || v.Revision < 0 || !slices.Contains([]string{"unread", "reading", "completed"}, v.State) {
		fail(c, 400, "无效阅读状态")
		return
	}
	ctx := c.Request.Context()
	user := c.MustGet("admin").(db.AdminRow).ID
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var source string
	var total int
	var version int64
	e = tx.QueryRow(ctx, `SELECT id::text,CASE WHEN format='EPUB' THEN jsonb_array_length(entries) ELSE page_count END,media_version FROM sources WHERE book_id=$1::uuid AND NOT missing AND issue='' AND (page_count>0 OR format='EPUB' AND jsonb_array_length(entries)>0) ORDER BY id LIMIT 1 FOR SHARE`, id).Scan(&source, &total, &version)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 422, "没有可用来源，暂不能调整状态")
		return
	}
	if failed(c, e) {
		return
	}
	page := 1
	if v.State == "completed" {
		page = total
	}
	var rev int64
	if v.Revision == 0 {
		e = tx.QueryRow(ctx, `INSERT INTO reading_progress(user_id,book_id,source_id,media_version,page,completed,state,fit) VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,'width') ON CONFLICT DO NOTHING RETURNING revision`, user, id, source, version, page, v.State == "completed", v.State).Scan(&rev)
	} else {
		e = tx.QueryRow(ctx, `UPDATE reading_progress SET source_id=$3::uuid,media_version=$4,page=$5,offset_ratio=0,locator='',completed=$6,state=$7,revision=revision+1,updated_at=now() WHERE user_id=$1 AND book_id=$2::uuid AND revision=$8 RETURNING revision`, user, id, source, version, page, v.State == "completed", v.State, v.Revision).Scan(&rev)
	}
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "阅读状态已更新，请刷新后重试")
		return
	}
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(200, gin.H{"revision": rev})
}
func (a api) createList(c *gin.Context) {
	var v struct {
		Name string `json:"name"`
	}
	if c.ShouldBindJSON(&v) != nil {
		fail(c, 400, "无效书单")
		return
	}
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || !personalText(v.Name, 80) {
		fail(c, 400, "书单名称需为1至80个字符")
		return
	}
	var id string
	e := a.pool.QueryRow(c.Request.Context(), `INSERT INTO personal_lists(user_id,name) VALUES($1,$2) RETURNING id::text`, c.MustGet("admin").(db.AdminRow).ID, v.Name).Scan(&id)
	if failed(c, e) {
		return
	}
	c.JSON(201, gin.H{"id": id, "revision": 1})
}
func (a api) changeList(c *gin.Context) {
	var v struct {
		Name     string   `json:"name"`
		Items    []string `json:"items"`
		Revision int64    `json:"revision"`
		Delete   bool     `json:"delete"`
	}
	id := c.Param("id")
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil || v.Revision < 1 || len(v.Items) > 200 {
		fail(c, 400, "书单无效或超过200部作品")
		return
	}
	v.Name = strings.TrimSpace(v.Name)
	if !v.Delete && (v.Name == "" || !personalText(v.Name, 80)) {
		fail(c, 400, "书单名称需为1至80个字符")
		return
	}
	seen := map[string]bool{}
	for _, s := range v.Items {
		if !validUUID(s) || seen[s] {
			fail(c, 400, "作品编号无效或重复")
			return
		}
		seen[s] = true
	}
	ctx := c.Request.Context()
	user := c.MustGet("admin").(db.AdminRow).ID
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var rev int64
	e = tx.QueryRow(ctx, `SELECT revision FROM personal_lists WHERE id=$1::uuid AND user_id=$2 FOR UPDATE`, id, user).Scan(&rev)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "书单不存在")
		return
	}
	if failed(c, e) {
		return
	}
	if rev != v.Revision {
		fail(c, 409, "书单已更新，请刷新后重试")
		return
	}
	if v.Delete {
		_, e = tx.Exec(ctx, `DELETE FROM personal_lists WHERE id=$1::uuid`, id)
	} else {
		var count int
		e = tx.QueryRow(ctx, `SELECT count(*) FROM shelf_series WHERE id=ANY($1::uuid[]) AND `+scopeSQL(c, "root_id"), v.Items).Scan(&count)
		if failed(c, e) {
			return
		}
		if count != len(v.Items) {
			fail(c, 400, "部分作品不存在")
			return
		}
		_, e = tx.Exec(ctx, `DELETE FROM personal_list_items WHERE list_id=$1::uuid AND `+seriesScope(c, "series_id"), id)
		if failed(c, e) {
			return
		}
		var hidden int
		e = tx.QueryRow(ctx, `SELECT count(*) FROM personal_list_items WHERE list_id=$1::uuid`, id).Scan(&hidden)
		if failed(c, e) {
			return
		}
		if hidden+len(v.Items) > 200 {
			fail(c, 400, "书单含暂不可见作品，总数不能超过200部")
			return
		}
		for i, s := range v.Items {
			_, e = tx.Exec(ctx, `INSERT INTO personal_list_items(list_id,series_id,position) VALUES($1::uuid,$2::uuid,$3)`, id, s, i)
			if failed(c, e) {
				return
			}
		}
		_, e = tx.Exec(ctx, `UPDATE personal_lists SET name=$2,revision=revision+1,updated_at=now() WHERE id=$1::uuid`, id, v.Name)
	}
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(200, gin.H{"revision": rev + 1})
}
func (a api) addBookmark(c *gin.Context) {
	var v struct {
		Book    string  `json:"book"`
		Source  string  `json:"source"`
		Version int64   `json:"media_version"`
		Page    int     `json:"page"`
		Offset  float64 `json:"offset"`
		Note    string  `json:"note"`
	}
	if c.ShouldBindJSON(&v) != nil || !validUUID(v.Book) || !validUUID(v.Source) || v.Page < 1 || v.Offset < 0 || v.Offset > 1 || !personalText(v.Note, 500) {
		fail(c, 400, "无效书签")
		return
	}
	if !a.allowObject(c, "book", v.Book) || !a.allowObject(c, "source", v.Source) {
		return
	}
	var id string
	e := a.pool.QueryRow(c.Request.Context(), `INSERT INTO personal_bookmarks(user_id,book_id,source_id,media_version,page,offset_ratio,locator,note) SELECT $1,book_id,id,media_version,$4,$5,CASE WHEN format='EPUB' THEN coalesce(entries->>($4::int-1),'') ELSE '' END,$6 FROM sources WHERE id=$2::uuid AND book_id=$3::uuid AND media_version=$7 AND NOT missing AND issue='' AND $4<=CASE WHEN format='EPUB' THEN jsonb_array_length(entries) ELSE page_count END RETURNING id::text`, c.MustGet("admin").(db.AdminRow).ID, v.Source, v.Book, v.Page, v.Offset, v.Note, v.Version).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "来源或页码已失效，请重新打开阅读器")
		return
	}
	if failed(c, e) {
		return
	}
	c.JSON(201, gin.H{"id": id})
}
func (a api) changeBookmark(c *gin.Context) {
	var v struct {
		Note   string `json:"note"`
		Delete bool   `json:"delete"`
	}
	id := c.Param("id")
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil || !personalText(v.Note, 500) {
		fail(c, 400, "无效书签")
		return
	}
	query := `UPDATE personal_bookmarks SET note=$3 WHERE id=$1::uuid AND user_id=$2`
	args := []any{id, c.MustGet("admin").(db.AdminRow).ID, v.Note}
	if v.Delete {
		query = `DELETE FROM personal_bookmarks WHERE id=$1::uuid AND user_id=$2`
		args = args[:2]
	}
	query += " AND " + bookScope(c, "book_id")
	r, e := a.pool.Exec(c.Request.Context(), query, args...)
	if failed(c, e) {
		return
	}
	if r.RowsAffected() == 0 {
		fail(c, 404, "书签不存在")
		return
	}
	c.Status(204)
}
