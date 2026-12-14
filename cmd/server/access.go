package main

import (
	"comicshelf/internal/db"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strings"
)

// scopeSQL only interpolates UUIDs loaded from the authorization table, never request text.
func scopeSQL(c *gin.Context, column string) string {
	if c.GetString("role") == "admin" && !c.GetBool("token") {
		return "true"
	}
	roots, _ := c.Get("roots")
	ids, _ := roots.([]string)
	quoted := []string{}
	for _, id := range ids {
		if validUUID(id) {
			quoted = append(quoted, "'"+id+"'::uuid")
		}
	}
	if len(quoted) == 0 {
		return "false"
	}
	return column + " IN (" + strings.Join(quoted, ",") + ")"
}
func seriesScope(c *gin.Context, column string) string {
	return column + " IN (SELECT id FROM shelf_series WHERE " + scopeSQL(c, "root_id") + ")"
}
func bookScope(c *gin.Context, column string) string {
	return column + " IN (SELECT b.id FROM shelf_books b JOIN shelf_editions e ON e.id=b.edition_id JOIN shelf_series t ON t.id=e.series_id WHERE " + scopeSQL(c, "t.root_id") + ")"
}
func (a api) authenticate(c *gin.Context) {
	if c.FullPath() == "/api/v1/opds" || strings.HasPrefix(c.FullPath(), "/api/v1/opds/") {
		c.Header("WWW-Authenticate", `Basic realm="ComicShelf OPDS", charset="UTF-8"`)
		if _, password, ok := c.Request.BasicAuth(); ok {
			c.Request.Header.Set("Authorization", "Bearer "+password)
		}
		a.authenticateToken(c)
		return
	}
	if c.GetHeader("Authorization") != "" {
		a.authenticateToken(c)
		return
	}
	var u db.AdminRow
	var role, name string
	e := a.pool.QueryRow(c.Request.Context(), `SELECT u.id,u.username,CASE WHEN u.is_admin THEN 'admin' ELSE u.role END,u.display_name FROM users u JOIN user_sessions s ON s.user_id=u.id WHERE s.digest=$1 AND s.expires_at>now() AND u.enabled`, session(c)).Scan(&u.ID, &u.Username, &role, &name)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 401, "请登录账号")
		return
	}
	if failed(c, e) {
		return
	}
	a.loadPrincipal(c, u, role, name)
}
func (a api) loadPrincipal(c *gin.Context, u db.AdminRow, role, name string) {
	c.Set("admin", u)
	c.Set("role", role)
	c.Set("display_name", name)
	rows, e := a.pool.Query(c.Request.Context(), `SELECT root_id::text FROM user_library_access WHERE user_id=$1`, u.ID)
	if failed(c, e) {
		return
	}
	roots, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if failed(c, e) {
		return
	}
	c.Set("roots", roots)
}
func (a api) allowObject(c *gin.Context, kind, id string) bool {
	if !validUUID(id) {
		fail(c, 400, "无效资源编号")
		return false
	}
	query := ""
	switch kind {
	case "root":
		query = `SELECT EXISTS(SELECT FROM library_roots WHERE id=$1::uuid AND ` + scopeSQL(c, "id") + `)`
	case "series":
		query = `SELECT EXISTS(SELECT FROM shelf_series WHERE id=$1::uuid AND ` + scopeSQL(c, "root_id") + `)`
	case "source":
		query = `SELECT EXISTS(SELECT FROM sources WHERE id=$1::uuid AND ` + scopeSQL(c, "root_id") + `)`
	case "task":
		query = `SELECT EXISTS(SELECT FROM scan_tasks WHERE id=$1::uuid AND ` + scopeSQL(c, "root_id") + `)`
	case "book":
		query = `SELECT EXISTS(SELECT FROM shelf_books b JOIN shelf_editions e ON e.id=b.edition_id JOIN shelf_series t ON t.id=e.series_id WHERE b.id=$1::uuid AND ` + scopeSQL(c, "t.root_id") + `)`
	default:
		fail(c, 403, "无权访问")
		return false
	}
	var ok bool
	e := a.pool.QueryRow(c.Request.Context(), query, id).Scan(&ok)
	if failed(c, e) {
		return false
	}
	if !ok {
		fail(c, 404, "资源不存在或未授权")
		return false
	}
	return true
}
func (a api) authorize(c *gin.Context) {
	if c.GetBool("token") && !a.authorizeToken(c) {
		return
	}
	role := c.GetString("role")
	path := strings.TrimPrefix(c.FullPath(), "/api/v1")
	write := c.Request.Method != "GET"
	ptPublic := !c.GetBool("token") && ((c.Request.Method == "GET" && (path == "/pt/items" || path == "/pt/downloads")) || (c.Request.Method == "POST" && path == "/pt/items/:id/download"))
	if (strings.HasPrefix(path, "/ai/") || path == "/pt/cookie-config") && (role != "admin" || c.GetBool("token")) {
		fail(c, 403, "需要管理员登录")
		return
	}
	adminOnly := strings.HasPrefix(path, "/classification/") || path == "/operations" || path == "/operations/logs" || path == "/cache" || strings.HasPrefix(path, "/cache/") || strings.HasPrefix(path, "/pt/") && !ptPublic || path == "/integrations" || strings.HasPrefix(path, "/users") || strings.HasPrefix(path, "/security") || strings.HasPrefix(path, "/sso") || path == "/settings" || strings.HasPrefix(path, "/settings/") || path == "/history" || path == "/directories" || path == "/libraries" && write
	if adminOnly && role != "admin" {
		fail(c, 403, "需要系统管理员权限")
		return
	}
	manage := path == "/management" || strings.HasPrefix(path, "/tasks") || strings.HasPrefix(path, "/schedules") || strings.HasPrefix(path, "/libraries/") || strings.HasPrefix(path, "/shelf/") && write || strings.HasPrefix(path, "/sources/") && write
	if manage && role == "reader" {
		fail(c, 403, "需要资源管理权限")
		return
	}
	id := c.Param("id")
	if strings.HasPrefix(path, "/tasks/:") {
		a.allowObject(c, "task", id)
		return
	}
	if strings.HasPrefix(path, "/schedules/:") {
		a.allowObject(c, "root", id)
		return
	}
	if role == "admin" && !c.GetBool("token") {
		return
	}
	switch {
	case strings.HasPrefix(path, "/sources/"), strings.HasPrefix(path, "/opds/sources/"):
		a.allowObject(c, "source", id)
	case strings.HasPrefix(path, "/books/"), strings.HasPrefix(path, "/personal/books/"):
		a.allowObject(c, "book", id)
	case strings.HasPrefix(path, "/shelf/"), strings.HasPrefix(path, "/personal/favorites/"):
		a.allowObject(c, "series", id)
	case strings.HasPrefix(path, "/libraries/"):
		a.allowObject(c, "root", id)
	}
}
