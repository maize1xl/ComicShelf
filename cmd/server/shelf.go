package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"comicshelf/internal/db"
	"comicshelf/internal/scanner"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// All catalog mutations use the same transaction lock. Existing links are never
// inferred again: rename, rescan and manual grouping keep their stable IDs.
func shelfLock(ctx context.Context, tx pgx.Tx) error {
	_, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(318704031)`)
	return e
}
func syncShelf(ctx context.Context, tx pgx.Tx) error {
	if e := shelfLock(ctx, tx); e != nil {
		return e
	}
	rows, e := tx.Query(ctx, `SELECT id::text,root_id::text,relative_path,format,embedded,manual FROM sources WHERE book_id IS NULL AND NOT missing AND (issue='' OR manual IS NOT NULL) ORDER BY root_id,relative_path`)
	if e != nil {
		return e
	}
	type source struct {
		id, root, path, format string
		embedded               scanner.Metadata
		manual                 *scanner.Metadata
	}
	var pending []source
	for rows.Next() {
		var s source
		if e = rows.Scan(&s.id, &s.root, &s.path, &s.format, &s.embedded, &s.manual); e != nil {
			rows.Close()
			return e
		}
		pending = append(pending, s)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, s := range pending {
		m := scanner.Merge(scanner.Guess(s.path, s.format), s.embedded)
		if s.manual != nil {
			m = *s.manual
		}
		if strings.TrimSpace(m.Title) == "" {
			m.Title = s.path
		}
		key, _ := json.Marshal([]string{strings.ToLower(m.Title), strings.ToLower(m.Author)})
		var seriesID, editionID, bookID string
		e = tx.QueryRow(ctx, `INSERT INTO shelf_series(root_id,match_key,title,author,status) VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(root_id,match_key) DO UPDATE SET match_key=excluded.match_key RETURNING coalesce(merged_into,id)::text`, s.root, string(key), m.Title, m.Author, m.Status).Scan(&seriesID)
		if e != nil {
			return e
		}
		e = tx.QueryRow(ctx, `INSERT INTO shelf_editions(series_id,name,publisher,language) VALUES($1::uuid,$2,$3,$4) ON CONFLICT(series_id,name,publisher,language) DO UPDATE SET name=excluded.name RETURNING id::text`, seriesID, m.Edition, m.Publisher, m.Language).Scan(&editionID)
		if e != nil {
			return e
		}
		bk, _ := json.Marshal([]string{m.Kind, m.Number})
		if m.Number == "" {
			bk = []byte(s.id)
		}
		e = tx.QueryRow(ctx, `INSERT INTO shelf_books(edition_id,match_key,number,kind,position) VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(edition_id,match_key) DO UPDATE SET match_key=excluded.match_key RETURNING id::text`, editionID, string(bk), m.Number, m.Kind, bookOrder(&book{Metadata: m})).Scan(&bookID)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE sources SET book_id=$2::uuid WHERE id=$1::uuid`, s.id, bookID); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE shelf_series SET updated_at=now(),revision=revision+1 WHERE id=$1::uuid`, seriesID); e != nil {
			return e
		}
	}
	return nil
}
func (a api) initializeShelf(ctx context.Context) error {
	tx, e := a.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = syncShelf(ctx, tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

const shelfSelect = `SELECT t.id::text,t.root_id::text,t.title,t.chinese_title,t.translation_note,coalesce(nullif(t.chinese_title,''),t.title) AS display_title,t.author,t.description,t.aliases,t.tags,t.status,t.revision,t.created_at,t.updated_at,
 CASE WHEN t.content_updated_at>=now()-interval '7 days' THEN CASE WHEN t.created_at=t.content_updated_at THEN '新增' ELSE '更新' END ELSE '' END AS activity,
 (t.cover_data IS NOT NULL) AS custom_cover,
 coalesce((SELECT id::text FROM sources WHERE id=t.cover_source AND NOT missing AND issue=''),(SELECT s.id::text FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN shelf_sources s ON s.book_id=b.id WHERE e.series_id=t.id AND NOT s.missing AND s.issue='' ORDER BY b.position,s.relative_path LIMIT 1),'') AS cover,
 (SELECT count(DISTINCT b.id) FROM shelf_sources s JOIN shelf_books b ON s.book_id=b.id JOIN shelf_editions e ON b.edition_id=e.id WHERE e.series_id=t.id) AS books,
 (SELECT count(*) FROM shelf_sources s JOIN shelf_books b ON s.book_id=b.id JOIN shelf_editions e ON b.edition_id=e.id WHERE e.series_id=t.id) AS sources,
 (SELECT coalesce(sum(s.page_count),0) FROM sources s JOIN shelf_books b ON s.book_id=b.id JOIN shelf_editions e ON b.edition_id=e.id WHERE e.series_id=t.id AND NOT s.missing) AS pages
 FROM shelf_series t `

func validUUID(s string) bool { var id pgtype.UUID; return id.Scan(s) == nil && id.Valid }
func (a api) shelf(g *gin.RouterGroup) {
	g.GET("/shelf", a.listShelf)
	g.GET("/shelf/:id", a.shelfDetail)
	g.PUT("/personal/collections/:id", a.collectionPreference)
	g.DELETE("/personal/collections/:id", a.collectionPreference)
	g.PUT("/shelf/:id", a.updateSeries)
	g.PUT("/shelf/:id/structure", a.structureSeries)
	g.GET("/shelf/:id/cover", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "无效的作品编号")
			return
		}
		var data []byte
		e := a.pool.QueryRow(c.Request.Context(), `SELECT cover_data FROM shelf_series WHERE id=$1::uuid`, c.Param("id")).Scan(&data)
		if errors.Is(e, pgx.ErrNoRows) || e == nil && len(data) == 0 {
			fail(c, 404, "未设置自定义封面")
			return
		}
		if failed(c, e) {
			return
		}
		c.Data(200, http.DetectContentType(data), data)
	})
}
func (a api) listShelf(c *gin.Context) {
	root := c.Query("root")
	if root != "" && !validUUID(root) {
		fail(c, 400, "无效的资源库")
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	if page > 100000 {
		page = 100000
	}
	size := 24
	if n, e := strconv.Atoi(c.Query("size")); e == nil && n >= 1 && n <= 60 {
		size = n
	}
	order := map[string]string{"title": "coalesce(nullif(t.chinese_title,''),t.title),t.id", "added": "t.created_at DESC,t.id", "updated": "t.updated_at DESC,t.id", "random": "md5(t.id::text || $7),t.id"}[c.Query("sort")]
	if order == "" {
		order = "coalesce(nullif(t.chinese_title,''),t.title),t.id"
	}
	where := ` WHERE ($1='' OR t.root_id::text=$1) AND ($2='' OR strpos(lower(t.title||' '||t.chinese_title||' '||t.author||' '||array_to_string(t.aliases,' ')||' '||array_to_string(t.tags,' ')),lower($2))>0)
 AND ($3='' OR strpos(lower(t.author),lower($3))>0) AND ($4='' OR $4=ANY(t.tags)) AND ($5='' OR t.status=$5)
 AND ($6='' OR EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN shelf_sources s ON s.book_id=b.id WHERE e.series_id=t.id AND s.format=$6))
 AND EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN shelf_sources s ON s.book_id=b.id WHERE e.series_id=t.id)`
	where += " AND " + scopeSQL(c, "t.root_id")
	args := []any{root, c.Query("q"), c.Query("author"), c.Query("tag"), c.Query("status"), c.Query("format")}
	var count int
	if failed(c, a.pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM shelf_series t`+where, args...).Scan(&count)) {
		return
	}
	// Reserve the seed parameter for every sort to keep one safe parameter layout.
	rows, e := a.pool.Query(c.Request.Context(), shelfSelect+where+` AND length($7::text)>=0 ORDER BY `+order+` LIMIT $8 OFFSET $9`, append(args, c.Query("seed"), size, (page-1)*size)...)
	if failed(c, e) {
		return
	}
	items, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	c.JSON(200, gin.H{"items": items, "total": count, "page": page, "size": size})
}
func (a api) shelfDetail(c *gin.Context) {
	id := c.Param("id")
	if !validUUID(id) {
		fail(c, 400, "无效的作品编号")
		return
	}
	rows, e := a.pool.Query(c.Request.Context(), shelfSelect+` WHERE t.id=$1::uuid AND EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN shelf_sources s ON s.book_id=b.id WHERE e.series_id=t.id)`, id)
	if failed(c, e) {
		return
	}
	item, e := pgx.CollectOneRow(rows, pgx.RowToMap)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "作品不存在")
		return
	}
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(c.Request.Context(), `SELECT b.id::text,b.number,b.kind,b.position,e.id::text AS edition_id,e.name AS edition,e.publisher,e.language,s.id::text AS source_id,s.relative_path AS path,s.format,s.page_count AS pages,jsonb_array_length(s.entries) AS parts,s.missing,s.issue,(NOT s.missing AND s.issue='' AND (s.page_count>0 OR s.format='EPUB' AND jsonb_array_length(s.entries)>0)) AS readable FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN shelf_sources s ON s.book_id=b.id WHERE e.series_id=$1::uuid ORDER BY b.position,e.name,e.publisher,e.language,b.number,s.relative_path`, id)
	if failed(c, e) {
		return
	}
	books, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	gaps, links := shelfCoverage(books)
	var prefer bool
	if !c.GetBool("token") && failed(c, a.pool.QueryRow(c.Request.Context(), `SELECT EXISTS(SELECT FROM collection_preferences WHERE user_id=$1 AND series_id=$2::uuid)`, c.MustGet("admin").(db.AdminRow).ID, id).Scan(&prefer)) {
		return
	}
	item["prefer_collections"] = prefer
	item["collection_links"] = links
	item["volumes"] = books
	item["gaps"] = gaps
	c.JSON(200, item)
}
func (a api) updateSeries(c *gin.Context) {
	id := c.Param("id")
	var p struct {
		Revision        int64    `json:"revision"`
		Title           string   `json:"title"`
		ChineseTitle    *string  `json:"chinese_title"`
		TranslationNote *string  `json:"translation_note"`
		Author          string   `json:"author"`
		Description     string   `json:"description"`
		Aliases         []string `json:"aliases"`
		Tags            []string `json:"tags"`
		Status          string   `json:"status"`
		Cover           string   `json:"cover"`
		Image           string   `json:"image"`
		ClearImage      bool     `json:"clear_image"`
	}
	if !validUUID(id) || c.ShouldBindJSON(&p) != nil || p.Revision < 0 {
		fail(c, 400, "无效的作品信息")
		return
	}
	p.Title = strings.TrimSpace(p.Title)
	for _, v := range []*string{p.ChineseTitle, p.TranslationNote} {
		if v != nil {
			*v = strings.TrimSpace(*v)
			if utf8.RuneCountInString(*v) > 300 || strings.ContainsRune(*v, 0) {
				fail(c, 400, "译名字段过长或含非法字符")
				return
			}
		}
	}
	if p.Title == "" || len(p.Aliases) > 30 || len(p.Tags) > 30 || utf8.RuneCountInString(p.Description) > 4000 {
		fail(c, 400, "请填写标题，简介最多 4000 字，别名和标签最多各 30 个")
		return
	}
	for _, v := range append([]string{p.Title, p.Author, p.Status}, append(p.Aliases, p.Tags...)...) {
		if utf8.RuneCountInString(v) > 300 || strings.ContainsRune(v, 0) {
			fail(c, 400, "字段过长或含非法字符")
			return
		}
	}
	if strings.ContainsRune(p.Description, 0) || p.Cover != "" && !validUUID(p.Cover) {
		fail(c, 400, "无效的封面或简介")
		return
	}
	var image []byte
	if p.Image != "" {
		var e error
		image, e = base64.StdEncoding.DecodeString(p.Image)
		if e != nil || len(image) > 2<<20 {
			fail(c, 400, "封面需为 2 MiB 以内图片")
			return
		}
		image, e = (scanner.Spec{Width: 960, Height: 1440, Quality: 90}).Thumbnail(c.Request.Context(), strings.NewReader(string(image)), int64(len(image)))
		if e != nil {
			fail(c, 422, "封面无法解码或超过图片预算")
			return
		}
	}
	if p.Aliases == nil {
		p.Aliases = []string{}
	}
	if p.Tags == nil {
		p.Tags = []string{}
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, shelfLock(ctx, tx)) {
		return
	}
	if p.Cover != "" {
		var ok bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM sources s JOIN shelf_books b ON s.book_id=b.id JOIN shelf_editions e ON b.edition_id=e.id WHERE s.id=$1::uuid AND e.series_id=$2::uuid)`, p.Cover, id).Scan(&ok)
		if failed(c, e) {
			return
		}
		if !ok {
			fail(c, 400, "封面来源必须属于该作品")
			return
		}
	}
	tag, e := tx.Exec(ctx, `UPDATE shelf_series SET chinese_title=coalesce($12,chinese_title),translation_note=coalesce($13,translation_note),title=$3,author=$4,description=$5,aliases=$6,tags=$7,status=$8,cover_source=nullif($9,'')::uuid,cover_data=CASE WHEN $11 THEN NULL WHEN $10::bytea IS NOT NULL THEN $10 ELSE cover_data END,updated_at=now(),revision=revision+1 WHERE id=$1::uuid AND revision=$2 AND merged_into IS NULL`, id, p.Revision, p.Title, p.Author, p.Description, p.Aliases, p.Tags, p.Status, p.Cover, image, p.ClearImage, p.ChineseTitle, p.TranslationNote)
	if failed(c, e) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "作品已更新，请重新打开详情")
		return
	}
	if failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}
func (a api) structureSeries(c *gin.Context) {
	id := c.Param("id")
	var p struct {
		Revision int64    `json:"revision"`
		Action   string   `json:"action"`
		Target   string   `json:"target"`
		Title    string   `json:"title"`
		Books    []string `json:"books"`
	}
	if !validUUID(id) || c.ShouldBindJSON(&p) != nil || p.Revision < 0 || len(p.Books) > 1000 || !slices.Contains([]string{"order", "split", "merge"}, p.Action) {
		fail(c, 400, "无效的整理参数")
		return
	}
	for _, b := range p.Books {
		if !validUUID(b) {
			fail(c, 400, "无效的卷册编号")
			return
		}
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, shelfLock(ctx, tx)) {
		return
	}
	var root string
	e = tx.QueryRow(ctx, `UPDATE shelf_series SET revision=revision+1,updated_at=now() WHERE id=$1::uuid AND revision=$2 AND merged_into IS NULL RETURNING root_id::text`, id, p.Revision).Scan(&root)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "作品已更新，请刷新")
		return
	}
	if failed(c, e) {
		return
	}
	if p.Action == "merge" {
		if !validUUID(p.Target) || p.Target == id {
			fail(c, 400, "请选择另一个目标作品")
			return
		}
		var targetRoot string
		e = tx.QueryRow(ctx, `SELECT root_id::text FROM shelf_series WHERE id=$1::uuid AND merged_into IS NULL`, p.Target).Scan(&targetRoot)
		if errors.Is(e, pgx.ErrNoRows) || e == nil && targetRoot != root {
			fail(c, 400, "仅能合并同一资源目录的作品")
			return
		}
		if failed(c, e) {
			return
		}
		// Preserve edition/book IDs even when edition labels collide.
		rows, e := tx.Query(ctx, `SELECT id::text FROM shelf_editions WHERE series_id=$1::uuid`, id)
		if failed(c, e) {
			return
		}
		ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if failed(c, e) {
			return
		}
		for _, eid := range ids {
			_, e = tx.Exec(ctx, `UPDATE shelf_editions SET name=name||' · 合并 '||left(id::text,8),series_id=$2::uuid WHERE id=$1::uuid`, eid, p.Target)
			if failed(c, e) {
				return
			}
		}
		_, e = tx.Exec(ctx, `UPDATE shelf_series SET merged_into=$2::uuid WHERE id=$1::uuid OR merged_into=$1::uuid`, id, p.Target)
		if failed(c, e) {
			return
		}
		_, e = tx.Exec(ctx, `UPDATE shelf_series SET updated_at=now(),revision=revision+1 WHERE id=$1::uuid`, p.Target)
		if failed(c, e) {
			return
		}
	} else {
		ids := map[string]bool{}
		for _, bid := range p.Books {
			if ids[bid] {
				fail(c, 400, "卷册不能重复")
				return
			}
			ids[bid] = true
		}
		rows, e := tx.Query(ctx, `SELECT b.id::text FROM shelf_books b JOIN shelf_editions e ON b.edition_id=e.id WHERE e.series_id=$1::uuid AND EXISTS(SELECT FROM shelf_sources s WHERE s.book_id=b.id)`, id)
		if failed(c, e) {
			return
		}
		all, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if failed(c, e) {
			return
		}
		for bid := range ids {
			if !slices.Contains(all, bid) {
				fail(c, 400, "卷册不属于该作品")
				return
			}
		}
		if len(ids) == 0 {
			fail(c, 400, "请选择卷册")
			return
		}
		if p.Action == "order" {
			if len(ids) != len(all) {
				fail(c, 400, "排序必须包含所有卷册")
				return
			}
			for i, bid := range p.Books {
				_, e = tx.Exec(ctx, `UPDATE shelf_books SET position=$2 WHERE id=$1::uuid`, bid, i)
				if failed(c, e) {
					return
				}
			}
		} else {
			p.Title = strings.TrimSpace(p.Title)
			if p.Title == "" || utf8.RuneCountInString(p.Title) > 300 || strings.ContainsRune(p.Title, 0) || len(ids) == len(all) {
				fail(c, 400, "填写新作品标题，并至少保留一册在原作品中")
				return
			}
			var target string
			e = tx.QueryRow(ctx, `INSERT INTO shelf_series(root_id,match_key,title,author) SELECT root_id,'manual:'||gen_random_uuid()::text,$2,author FROM shelf_series WHERE id=$1::uuid RETURNING id::text`, id, p.Title).Scan(&target)
			if failed(c, e) {
				return
			}
			for _, bid := range p.Books {
				var edition string
				e = tx.QueryRow(ctx, `INSERT INTO shelf_editions(series_id,name,publisher,language) SELECT $2::uuid,e.name,e.publisher,e.language FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id WHERE b.id=$1::uuid ON CONFLICT(series_id,name,publisher,language) DO UPDATE SET name=excluded.name RETURNING id::text`, bid, target).Scan(&edition)
				if failed(c, e) {
					return
				}
				_, e = tx.Exec(ctx, `UPDATE shelf_books SET edition_id=$2::uuid WHERE id=$1::uuid`, bid, edition)
				if failed(c, e) {
					return
				}
			}
		}
	}
	// A cover selection must not keep pointing to a source moved to another work.
	_, e = tx.Exec(ctx, `UPDATE shelf_series t SET cover_source=NULL WHERE cover_source IS NOT NULL AND NOT EXISTS(SELECT FROM sources s JOIN shelf_books b ON s.book_id=b.id JOIN shelf_editions e ON b.edition_id=e.id WHERE s.id=t.cover_source AND e.series_id=t.id)`)
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(200, gin.H{"message": fmt.Sprintf("已完成%s", map[string]string{"merge": "合并", "split": "拆分", "order": "排序"}[p.Action])})
}
