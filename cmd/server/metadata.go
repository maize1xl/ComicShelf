package main

import (
	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strings"
)

type metadataInput struct {
	Genres   []string `json:"genres"`
	Styles   []string `json:"styles"`
	WorkType string   `json:"work_type"`
	Rating   string   `json:"rating"`
	Revision int64    `json:"revision"`
}

func metadataLabels(values []string) ([]string, bool) {
	if len(values) > 30 {
		return nil, false
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len([]rune(v)) < 1 || len([]rune(v)) > 40 {
			return nil, false
		}
		if !seen[v] {
			out = append(out, v)
			seen[v] = true
		}
	}
	return out, true
}
func validRating(s string) bool { return s == "unknown" || s == "general" || s == "adult" }
func validLanguage(s string) bool {
	switch s {
	case "unknown", "zh-Hans", "zh-Hant", "ja", "multi", "other":
		return true
	}
	return false
}

func (a api) metadata(g *gin.RouterGroup) {
	g.GET("/shelf/:id/metadata", func(c *gin.Context) {
		if !a.allowObject(c, "series", c.Param("id")) {
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT coalesce(m.genres,'{}'::text[]) AS genres,coalesce(m.styles,'{}'::text[]) AS styles,coalesce(m.work_type,'unknown') AS work_type,coalesce(m.rating,'unknown') AS rating,coalesce(m.manual_confirmed,false) AS manual_confirmed,coalesce(m.revision,0) AS revision FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.id=$1::uuid`, c.Param("id"))
		if failed(c, e) {
			return
		}
		item, e := pgx.CollectOneRow(rows, pgx.RowToMap)
		if failed(c, e) {
			return
		}
		c.JSON(200, item)
	})
	g.PUT("/shelf/:id/metadata", func(c *gin.Context) {
		if !a.allowObject(c, "series", c.Param("id")) {
			return
		}
		var in metadataInput
		if c.ShouldBindJSON(&in) != nil || !validRating(in.Rating) || in.Revision < 0 || len([]rune(in.WorkType)) > 40 {
			fail(c, 400, "分类格式无效")
			return
		}
		genres, ok := metadataLabels(in.Genres)
		if !ok {
			fail(c, 400, "题材最多30项，每项1至40字")
			return
		}
		styles, ok := metadataLabels(in.Styles)
		if !ok {
			fail(c, 400, "风格最多30项，每项1至40字")
			return
		}
		if in.WorkType == "" {
			in.WorkType = "unknown"
		}
		tx, e := a.pool.Begin(c.Request.Context())
		if failed(c, e) {
			return
		}
		defer tx.Rollback(c.Request.Context())
		if failed(c, shelfLock(c.Request.Context(), tx)) {
			return
		}
		var oldRating string
		var oldRevision int64
		e = tx.QueryRow(c.Request.Context(), `SELECT coalesce(m.rating,'unknown'),coalesce(m.revision,0) FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.id=$1::uuid`, c.Param("id")).Scan(&oldRating, &oldRevision)
		if failed(c, e) {
			return
		}
		if oldRevision != in.Revision {
			fail(c, 409, "分类已变更，请重新加载")
			return
		}
		if oldRating != in.Rating && c.GetString("role") != "admin" {
			fail(c, 403, "内容分级需由系统管理员确认")
			return
		}
		_, e = tx.Exec(c.Request.Context(), `INSERT INTO series_metadata(series_id,genres,styles,work_type,rating,manual_confirmed,updated_by) VALUES($1::uuid,$2,$3,$4,$5,true,$6) ON CONFLICT(series_id) DO UPDATE SET genres=EXCLUDED.genres,styles=EXCLUDED.styles,work_type=EXCLUDED.work_type,rating=EXCLUDED.rating,manual_confirmed=true,updated_by=EXCLUDED.updated_by,updated_at=now(),revision=series_metadata.revision+1`, c.Param("id"), genres, styles, in.WorkType, in.Rating, c.MustGet("admin").(db.AdminRow).ID)
		if failed(c, e) {
			return
		}
		if failed(c, tx.Commit(c.Request.Context())) {
			return
		}
		c.Status(204)
	})
	g.GET("/shelf/:id/editions/metadata", func(c *gin.Context) {
		if !a.allowObject(c, "series", c.Param("id")) {
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT e.id::text,coalesce(m.language,'unknown') AS language,coalesce(m.revision,0) AS revision,coalesce(m.manual_confirmed,false) AS manual_confirmed FROM shelf_editions e LEFT JOIN edition_metadata m ON m.edition_id=e.id WHERE e.series_id=$1::uuid ORDER BY e.id`, c.Param("id"))
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
	g.PUT("/shelf/:id/editions/:edition/metadata", func(c *gin.Context) {
		if !a.allowObject(c, "series", c.Param("id")) {
			return
		}
		var in struct {
			Language string `json:"language"`
			Revision int64  `json:"revision"`
		}
		if !validUUID(c.Param("edition")) || c.ShouldBindJSON(&in) != nil || !validLanguage(in.Language) || in.Revision < 0 {
			fail(c, 400, "语言信息无效")
			return
		}
		tx, e := a.pool.Begin(c.Request.Context())
		if failed(c, e) {
			return
		}
		defer tx.Rollback(c.Request.Context())
		if failed(c, shelfLock(c.Request.Context(), tx)) {
			return
		}
		var revision int64
		e = tx.QueryRow(c.Request.Context(), `SELECT coalesce(m.revision,0) FROM shelf_editions e LEFT JOIN edition_metadata m ON m.edition_id=e.id WHERE e.id=$1::uuid AND e.series_id=$2::uuid`, c.Param("edition"), c.Param("id")).Scan(&revision)
		if e == pgx.ErrNoRows {
			fail(c, 404, "版本不存在")
			return
		}
		if failed(c, e) {
			return
		}
		if revision != in.Revision {
			fail(c, 409, "版本信息已变更")
			return
		}
		_, e = tx.Exec(c.Request.Context(), `INSERT INTO edition_metadata(edition_id,language,provenance,manual_confirmed) VALUES($1::uuid,$2,'人工确认',true) ON CONFLICT(edition_id) DO UPDATE SET language=EXCLUDED.language,provenance='人工确认',manual_confirmed=true,revision=edition_metadata.revision+1,updated_at=now()`, c.Param("edition"), in.Language)
		if failed(c, e) {
			return
		}
		if !failed(c, tx.Commit(c.Request.Context())) {
			c.Status(204)
		}
	})
}
