package main

import (
	"comicshelf/internal/db"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strconv"
	"strings"
)

// All media routes and catalog queries select the same readable copy. EPUB chapters
// are not image pages. Do not return paths or actual archive member names.
const komgaFrom = ` FROM shelf_series t JOIN shelf_editions e ON e.series_id=t.id
 JOIN shelf_books b ON b.edition_id=e.id
 LEFT JOIN reading_progress p ON p.book_id=b.id AND p.user_id=$1
 JOIN LATERAL (SELECT s.id,s.media_version,s.page_count,s.format,s.indexed_at FROM sources s
 WHERE s.book_id=b.id AND s.root_id=t.root_id AND NOT s.missing AND s.issue='' AND s.page_count>0
 AND s.format IN ('IMAGES','ZIP','RAR4','RAR5','7Z','PDF')
 ORDER BY (s.id=p.source_id) DESC,s.relative_path,s.id LIMIT 1) src ON true
 LEFT JOIN LATERAL (SELECT p.state WHERE p.source_id=src.id AND p.media_version=src.media_version AND p.page<=src.page_count) current_progress ON true `

func (a api) komgaMedia(c *gin.Context) {
	ctx := c.Request.Context()
	uid := c.MustGet("admin").(db.AdminRow).ID
	id := c.Param("id")
	if !validUUID(id) {
		fail(c, 404, "资源不存在")
		return
	}
	column := "b.id"
	if strings.Contains(c.FullPath(), "/series/") {
		column = "t.id"
	}
	var p progress
	var total int
	err := a.pool.QueryRow(ctx, `SELECT src.id::text,src.page_count,src.media_version,coalesce(p.revision,0),coalesce(p.mode,pref.mode,'single'),coalesce(p.direction,pref.direction,'rtl'),coalesce(p.fit,pref.fit,'width')`+komgaFrom+`
 LEFT JOIN reader_preferences pref ON pref.user_id=$1 WHERE t.merged_into IS NULL AND `+scopeSQL(c, "t.root_id")+` AND `+column+`=$2::uuid ORDER BY e.name,b.position,b.id LIMIT 1`, uid, id).Scan(&p.Source, &total, &p.MediaVersion, &p.Revision, &p.Mode, &p.Direction, &p.Fit)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, 404, "资源不存在或未授权")
		return
	}
	if failed(c, err) {
		return
	}
	switch c.Request.Method {
	case "DELETE":
		if p.Revision > 0 {
			tag, err := a.pool.Exec(ctx, `DELETE FROM reading_progress WHERE user_id=$1 AND book_id=$2::uuid AND revision=$3`, uid, id, p.Revision)
			if failed(c, err) {
				return
			}
			if tag.RowsAffected() == 0 {
				fail(c, 409, "阅读进度已变化")
				return
			}
		}
		c.Status(204)
		return
	case "PATCH":
		var in struct {
			Page      *int
			Completed *bool
		}
		if c.ShouldBindJSON(&in) != nil || in.Page == nil && (in.Completed == nil || !*in.Completed) || in.Page != nil && (*in.Page < 1 || *in.Page > total) {
			fail(c, 400, "无效的阅读进度")
			return
		}
		if in.Page != nil {
			p.Page = *in.Page
		}
		p.Completed = p.Page == total
		if in.Completed != nil {
			p.Completed = *in.Completed
		}
		if p.Completed {
			p.Page = total
		}
		a.persistProgress(c, id, p, 204)
		return
	}
	if strings.HasSuffix(c.FullPath(), "/pages") {
		pages := make([]gin.H, 0, total)
		for i := 1; i <= total; i++ {
			pages = append(pages, gin.H{"number": i, "fileName": fmt.Sprintf("%05d.webp", i), "mediaType": "image/webp", "size": ""})
		}
		c.JSON(200, pages)
		return
	}
	page := c.Param("page")
	if page != "" {
		n, err := strconv.ParseInt(page, 10, 32)
		if c.Query("zero_based") == "true" {
			n++
		}
		if err != nil || n < 1 || n > int64(total) {
			fail(c, 404, "页面不存在")
			return
		}
		page = strconv.FormatInt(n, 10)
	}
	c.Params = gin.Params{{Key: "id", Value: p.Source}, {Key: "page", Value: page}}
	a.coverHandler()(c)
}
