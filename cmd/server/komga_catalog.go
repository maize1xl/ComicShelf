package main

import (
	"comicshelf/internal/db"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strconv"
	"strings"
)

type komgaQuery struct{ args []any }

func (q *komgaQuery) param(v any) string {
	q.args = append(q.args, v)
	return fmt.Sprintf("$%d", len(q.args))
}

// Only whitelisted column names and operators enter SQL. Both tagged operator
// objects and the shorthand used by older clients are accepted.
func (q *komgaQuery) condition(node map[string]json.RawMessage, depth int) string {
	if depth > 10 || len(node) > 1 {
		return ""
	}
	if len(node) == 0 {
		return "true"
	}
	for key, raw := range node {
		if key == "allOf" || key == "anyOf" {
			var children []map[string]json.RawMessage
			if json.Unmarshal(raw, &children) != nil {
				return ""
			}
			parts := []string{}
			for _, child := range children {
				part := q.condition(child, depth+1)
				if part == "" {
					return ""
				}
				parts = append(parts, part)
			}
			if len(parts) == 0 {
				return "true"
			}
			join := " AND "
			if key == "anyOf" {
				join = " OR "
			}
			return "(" + strings.Join(parts, join) + ")"
		}
		var op struct {
			Operator, Value string
			Is, IsNot       *string
			IsTrue, IsFalse json.RawMessage
		}
		if json.Unmarshal(raw, &op) != nil {
			return ""
		}
		if op.Is != nil {
			op.Operator = "is"
			op.Value = *op.Is
		}
		if op.IsNot != nil {
			op.Operator = "isNot"
			op.Value = *op.IsNot
		}
		if key == "deleted" || key == "oneShot" || key == "oneshot" {
			if op.Operator == "isFalse" || op.IsFalse != nil {
				return "true"
			}
			if op.Operator == "isTrue" || op.IsTrue != nil {
				return "false"
			}
			return ""
		}
		column := map[string]string{"libraryId": "root", "seriesId": "series", "readStatus": "status", "mediaProfile": "profile", "mediaStatus": "media_status", "bookId": "id"}[key]
		if column == "" {
			return ""
		}
		switch op.Operator {
		case "is":
			return column + "=" + q.param(op.Value)
		case "isNot":
			return column + "<>" + q.param(op.Value)
		}
	}
	return ""
}

const komgaFields = `t.root_id::text AS root,t.id::text AS series,coalesce(nullif(t.chinese_title,''),t.title) AS title,t.title AS original,t.aliases,t.author,t.description,t.tags,'DIVINA'::text AS profile,'READY'::text AS media_status,`
const komgaBookFields = `b.id::text AS id,b.created_at AS created,src.indexed_at AS modified,b.position,b.number,b.kind,e.name AS edition,src.page_count AS pages,src.format,p.updated_at AS progress_time,p.page,
 CASE WHEN p.source_id=src.id AND p.media_version=src.media_version AND p.page<=src.page_count AND p.state<>'unread' THEN CASE WHEN p.completed THEN 'READ' ELSE 'IN_PROGRESS' END ELSE 'UNREAD' END AS status`
const komgaSeriesFields = `t.id::text AS id,t.created_at AS created,t.updated_at AS modified,count(*) AS books,
 count(*) FILTER(WHERE current_progress.state='completed') AS done,count(*) FILTER(WHERE current_progress.state='reading') AS reading,
 CASE WHEN count(*) FILTER(WHERE current_progress.state='completed')=count(*) THEN 'READ' WHEN count(*) FILTER(WHERE current_progress.state IN ('completed','reading'))>0 THEN 'IN_PROGRESS' ELSE 'UNREAD' END AS status`

func (a api) komgaList(series bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		q := komgaQuery{args: []any{c.MustGet("admin").(db.AdminRow).ID}}
		page, pe := strconv.ParseInt(c.DefaultQuery("page", "0"), 10, 32)
		size, se := strconv.ParseInt(c.DefaultQuery("size", "20"), 10, 32)
		unpaged := c.Query("unpaged") == "true"
		if pe != nil || se != nil || page < 0 || size < 1 {
			fail(c, 400, "分页参数无效")
			return
		}
		if !unpaged {
			size = min(size, 1000)
		}
		fields, group, order := komgaBookFields, "", "title,edition,position"
		if series {
			fields, group, order = komgaSeriesFields, " GROUP BY t.id", "title"
		}
		where := "t.merged_into IS NULL AND " + scopeSQL(c, "t.root_id")
		path := c.FullPath()
		id := c.Param("id")
		detail := id != "" && !strings.HasSuffix(path, "/books")
		if id != "" {
			col := "b.id"
			if series || !detail {
				col = "t.id"
			}
			if !validUUID(id) {
				fail(c, 404, "资源不存在")
				return
			}
			if !detail && !a.allowObject(c, "series", id) {
				return
			}
			where += " AND " + col + "=" + q.param(id) + "::uuid"
		}
		var body struct {
			FullTextSearch string
			Condition      map[string]json.RawMessage
		}
		body.FullTextSearch = c.Query("search")
		if c.Request.Method == "POST" && c.Request.ContentLength != 0 && c.ShouldBindJSON(&body) != nil {
			fail(c, 400, "查询参数无效")
			return
		}
		filters := q.condition(body.Condition, 0)
		if filters == "" {
			fail(c, 400, "暂不支持该筛选条件")
			return
		}
		if text := strings.TrimSpace(body.FullTextSearch); text != "" {
			expression := "concat_ws(' ',title,original,array_to_string(aliases,' '),author)"
			if !series {
				expression = "concat_ws(' '," + expression + ",edition,kind,number)"
			}
			filters += " AND strpos(lower(" + expression + "),lower(" + q.param(text) + "))>0"
		}
		for key, col := range map[string]string{"library_id": "root", "series_id": "series", "read_status": "status", "media_status": "media_status"} {
			if vals := c.QueryArray(key); len(vals) > 0 {
				filters += " AND " + col + "=ANY(" + q.param(strings.Split(strings.Join(vals, ","), ",")) + "::text[])"
			}
		}
		switch {
		case strings.HasSuffix(path, "/ondeck"):
			filters += " AND status='IN_PROGRESS'"
			order = "progress_time DESC"
		case strings.HasSuffix(path, "/new"):
			order = "created DESC"
		case strings.HasSuffix(path, "/latest"), strings.HasSuffix(path, "/updated"):
			order = "modified DESC"
		}
		sort := strings.Split(c.Query("sort"), ",")
		col := map[string]string{"metadata.titleSort": "title", "metadata.title": "title", "name": "title", "createdDate": "created", "created": "created", "lastModifiedDate": "modified", "lastModified": "modified", "fileLastModified": "modified"}[sort[0]]
		if !series && (sort[0] == "metadata.numberSort" || sort[0] == "number") {
			col = "position"
		}
		if col != "" {
			order = col
			if len(sort) > 1 && strings.EqualFold(sort[1], "desc") {
				order += " DESC"
			}
		}
		base := `WITH catalog AS (SELECT ` + komgaFields + fields + komgaFrom + ` WHERE ` + where + group + `) `
		query := base + `SELECT *,count(*) OVER() AS total FROM catalog WHERE ` + filters + ` ORDER BY ` + order + `,id`
		if !unpaged {
			query += fmt.Sprintf(" LIMIT %d OFFSET %d", size, page*size)
		} else {
			page = 0
		}
		rows, err := a.pool.Query(ctx, query, q.args...)
		if failed(c, err) {
			return
		}
		data, err := pgx.CollectRows(rows, pgx.RowToMap)
		if failed(c, err) {
			return
		}
		var total int64
		items := make([]gin.H, 0, len(data))
		for _, row := range data {
			total = row["total"].(int64)
			items = append(items, komgaDTO(row, series))
		}
		if detail {
			if len(items) == 0 {
				fail(c, 404, "资源不存在或未授权")
				return
			}
			c.JSON(200, items[0])
			return
		}
		if page > 0 && len(items) == 0 && failed(c, a.pool.QueryRow(ctx, base+"SELECT count(*) FROM catalog WHERE "+filters, q.args...).Scan(&total)) {
			return
		}
		if unpaged {
			size = max(total, 1)
		}
		pages := (total + size - 1) / size
		sorting := gin.H{"sorted": true, "unsorted": false, "empty": false}
		c.JSON(200, gin.H{"content": items, "empty": len(items) == 0, "first": page == 0, "last": page+1 >= pages, "number": page, "numberOfElements": len(items), "size": size, "totalElements": total, "totalPages": pages, "sort": sorting, "pageable": gin.H{"pageNumber": page, "pageSize": size, "offset": page * size, "paged": !unpaged, "unpaged": unpaged, "sort": sorting}})
	}
}

func komgaDTO(r map[string]any, series bool) gin.H {
	title := r["title"].(string)
	empty := []string{}
	authors := []gin.H{}
	if r["author"] != "" {
		authors = append(authors, gin.H{"name": r["author"], "role": "writer"})
	}
	m := gin.H{"title": title, "summary": r["description"], "created": r["created"], "lastModified": r["modified"], "links": empty, "tags": r["tags"]}
	dto := gin.H{"id": r["id"], "libraryId": r["root"], "created": r["created"], "lastModified": r["modified"], "fileLastModified": r["modified"], "name": title, "url": "", "deleted": false, "oneshot": false, "metadata": m}
	if series {
		m["titleSort"] = title
		m["status"] = "ONGOING"
		m["readingDirection"] = "RIGHT_TO_LEFT"
		m["publisher"] = ""
		m["language"] = ""
		m["genres"] = empty
		m["sharingLabels"] = empty
		m["alternateTitles"] = empty
		if r["original"] != title {
			m["alternateTitles"] = []gin.H{{"label": "原名", "title": r["original"]}}
		}
		dto["booksCount"] = r["books"]
		dto["booksReadCount"] = r["done"]
		dto["booksInProgressCount"] = r["reading"]
		dto["booksUnreadCount"] = r["books"].(int64) - r["done"].(int64) - r["reading"].(int64)
		dto["booksMetadata"] = gin.H{"authors": authors, "created": r["created"], "lastModified": r["modified"], "notableEntities": empty, "summary": "", "summaryNumber": "", "tags": r["tags"]}
		for _, name := range strings.Fields("ageRating alternateTitles genres language links publisher readingDirection sharingLabels status summary tags title titleSort totalBookCount") {
			m[name+"Lock"] = false
		}
	} else {
		name := strings.TrimSpace(fmt.Sprintf("%s %s %s%s", title, r["edition"], r["kind"], r["number"]))
		m["title"] = name
		m["authors"] = authors
		m["number"] = r["number"]
		m["isbn"] = ""
		m["notableEntities"] = empty
		for _, key := range strings.Fields("authors isbn links notableEntities number numberSort releaseDate summary tags title") {
			m[key+"Lock"] = false
		}
		dto["name"] = name
		dto["seriesId"] = r["series"]
		dto["seriesTitle"] = title
		position := r["position"].(float64)
		if position < 0 || position > 2147483647 {
			position = 0
		}
		dto["number"] = int(position)
		m["numberSort"] = position
		dto["sizeBytes"] = 0
		dto["size"] = ""
		dto["fileHash"] = ""
		media := map[string]string{"PDF": "application/pdf", "ZIP": "application/zip", "RAR4": "application/vnd.rar", "RAR5": "application/vnd.rar", "7Z": "application/x-7z-compressed", "IMAGES": "image/webp"}
		dto["media"] = gin.H{"pagesCount": r["pages"], "mediaType": media[r["format"].(string)], "mediaProfile": "DIVINA", "status": "READY", "comment": "", "epubDivinaCompatible": false, "epubIsKepub": false}
		if r["status"] != "UNREAD" {
			stamp := r["progress_time"]
			dto["readProgress"] = gin.H{"completed": r["status"] == "READ", "page": r["page"], "created": stamp, "lastModified": stamp, "readDate": stamp, "deviceId": "", "deviceName": ""}
		}
	}
	return dto
}
