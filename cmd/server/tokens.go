package main

import (
	"comicshelf/internal/db"
	"crypto/rand"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"net"
	"net/http"
	"strings"
)

type mcpBridgeKey struct{}

var tokenScopes = map[string]bool{"download:read": true, "library:read": true, "reader:read": true, "personal:read": true, "personal:write": true, "tasks:read": true, "scan:write": true}

func (a api) authenticateToken(c *gin.Context) {
	host, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
	if c.Request.TLS == nil && !net.ParseIP(host).IsLoopback() {
		fail(c, 403, "访问令牌仅允许本机HTTP或HTTPS连接")
		return
	}
	auth := c.GetHeader("Authorization")
	parts := strings.Fields(auth)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !strings.HasPrefix(parts[1], "cs_") || len(parts[1]) > 200 {
		fail(c, 401, "需要有效的 Bearer 访问令牌")
		return
	}
	var u db.AdminRow
	var id, role, name string
	var scopes []string
	e := a.pool.QueryRow(c.Request.Context(), `SELECT t.id::text,u.id,u.username,CASE WHEN u.is_admin THEN 'admin' ELSE u.role END,u.display_name,t.scopes FROM api_tokens t JOIN users u ON u.id=t.user_id WHERE t.digest=$1 AND t.revoked_at IS NULL AND t.expires_at>now() AND u.enabled`, digest(parts[1])).Scan(&id, &u.ID, &u.Username, &role, &name, &scopes)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 401, "访问令牌已失效或账号不可用")
		return
	}
	if failed(c, e) {
		return
	}
	var apiOn, mcpOn, writeOn bool
	e = a.pool.QueryRow(c.Request.Context(), `SELECT api_enabled,mcp_enabled,write_enabled FROM integration_settings WHERE singleton`).Scan(&apiOn, &mcpOn, &writeOn)
	if failed(c, e) {
		return
	}
	viaMCP, _ := c.Request.Context().Value(mcpBridgeKey{}).(bool)
	if c.FullPath() == "/mcp" {
		viaMCP = true
	}
	if (viaMCP && !mcpOn) || (!viaMCP && !apiOn) {
		fail(c, 403, "此开放模块未启用")
		return
	}
	rows, e := a.pool.Query(c.Request.Context(), `SELECT tr.root_id::text FROM api_token_roots tr WHERE tr.token_id=$1::uuid AND ($3='admin' OR EXISTS(SELECT FROM user_library_access u WHERE u.user_id=$2 AND u.root_id=tr.root_id))`, id, u.ID, role)
	if failed(c, e) {
		return
	}
	roots, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if failed(c, e) {
		return
	}
	c.Set("admin", u)
	c.Set("role", role)
	c.Set("display_name", name)
	c.Set("roots", roots)
	c.Set("token", true)
	c.Set("token_id", id)
	c.Set("token_scopes", scopes)
	c.Set("external_writes", writeOn)
	_, e = a.pool.Exec(c.Request.Context(), `UPDATE api_tokens SET last_used_at=now() WHERE id=$1::uuid AND (last_used_at IS NULL OR last_used_at<now()-interval '5 minutes')`, id)
	if failed(c, e) {
		return
	}
}
func hasScope(c *gin.Context, want string) bool {
	v, _ := c.Get("token_scopes")
	scopes, _ := v.([]string)
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}
func requiredTokenScope(path, method string) string {
	read := method == http.MethodGet
	switch {
	case read && path == "/opds/sources/:id/file":
		return "download:read"
	case read && (path == "/opds" || path == "/opds/search" || path == "/opds/sources/:id/cover"):
		return "library:read"
	case read && (path == "/libraries" || path == "/shelf" || path == "/shelf/:id" || path == "/shelf/:id/cover"):
		return "library:read"
	case read && (path == "/sources/:id/cover" || path == "/sources/:id/pages/:page" || path == "/sources/:id/parts/:part" || path == "/sources/:id/parts/:part/images/:image" || path == "/books/:id/reader"):
		return "reader:read"
	case read && (path == "/personal" || path == "/personal/items"):
		return "personal:read"
	case method == "PUT" && (path == "/personal/preferences" || path == "/personal/favorites/:id" || path == "/personal/books/:id/state" || path == "/personal/lists/:id" || path == "/personal/bookmarks/:id" || path == "/books/:id/progress"):
		return "personal:write"
	case method == "POST" && (path == "/personal/lists" || path == "/personal/bookmarks"):
		return "personal:write"
	case read && (path == "/tasks" || path == "/tasks/events" || path == "/management" || path == "/pt/items" || path == "/pt/downloads"):
		return "tasks:read"
	case method == "POST" && (path == "/libraries/:id/scan" || path == "/libraries/:id/cancel" || path == "/tasks/:id/retry" || path == "/tasks/:id/cancel"):
		return "scan:write"
	}
	return ""
}
func (a api) authorizeToken(c *gin.Context) bool {
	scope := requiredTokenScope(strings.TrimPrefix(c.FullPath(), "/api/v1"), c.Request.Method)
	if scope == "" || !hasScope(c, scope) {
		fail(c, 403, "此令牌未授权该接口或操作范围")
		return false
	}
	if strings.HasSuffix(scope, ":write") && !c.GetBool("external_writes") {
		fail(c, 403, "外部写入未启用")
		return false
	}
	return true
}
func (a api) externalAudit(c *gin.Context) {
	c.Next()
	if c.GetBool("token") && c.Request.Method != "GET" && c.Writer.Status() < 300 {
		action := "token.write"
		target := c.GetString("token_id") + " " + c.Request.Method + " " + c.FullPath()
		_ = audit(c.Request.Context(), a.pool, c.MustGet("admin").(db.AdminRow).ID, action, target)
	}
}
func (a api) integrations(g *gin.RouterGroup) {
	g.GET("/integrations", func(c *gin.Context) {
		var apiOn, mcpOn, writeOn bool
		var revision int64
		e := a.pool.QueryRow(c.Request.Context(), `SELECT api_enabled,mcp_enabled,write_enabled,revision FROM integration_settings`).Scan(&apiOn, &mcpOn, &writeOn, &revision)
		if !failed(c, e) {
			c.JSON(200, gin.H{"api_enabled": apiOn, "mcp_enabled": mcpOn, "write_enabled": writeOn, "revision": revision})
		}
	})
	g.PUT("/integrations", func(c *gin.Context) {
		var in struct {
			API      bool  `json:"api_enabled"`
			MCP      bool  `json:"mcp_enabled"`
			Write    bool  `json:"write_enabled"`
			Revision int64 `json:"revision"`
		}
		if c.ShouldBindJSON(&in) != nil || in.Revision < 1 {
			fail(c, 400, "配置格式无效")
			return
		}
		ctx := c.Request.Context()
		tx, e := a.pool.Begin(ctx)
		if failed(c, e) {
			return
		}
		defer tx.Rollback(ctx)
		tag, e := tx.Exec(ctx, `UPDATE integration_settings SET api_enabled=$1,mcp_enabled=$2,write_enabled=$3,revision=revision+1 WHERE singleton AND revision=$4`, in.API, in.MCP, in.Write, in.Revision)
		if failed(c, e) {
			return
		}
		if tag.RowsAffected() != 1 {
			fail(c, 409, "配置已更新，请刷新后重试")
			return
		}
		if failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "integration.configure", "modules")) || failed(c, tx.Commit(ctx)) {
			return
		}
		c.Status(204)
	})
	g.GET("/account/tokens", a.listTokens)
	g.POST("/account/tokens", a.createToken)
	g.POST("/account/tokens/:id/revoke", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "令牌编号无效")
			return
		}
		ctx := c.Request.Context()
		tx, e := a.pool.Begin(ctx)
		if failed(c, e) {
			return
		}
		defer tx.Rollback(ctx)
		u := c.MustGet("admin").(db.AdminRow)
		tag, e := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at=coalesce(revoked_at,now()) WHERE id=$1::uuid AND user_id=$2`, c.Param("id"), u.ID)
		if failed(c, e) {
			return
		}
		if tag.RowsAffected() != 1 {
			fail(c, 404, "令牌不存在")
			return
		}
		if failed(c, audit(ctx, tx, u.ID, "token.revoke", c.Param("id"))) || failed(c, tx.Commit(ctx)) {
			return
		}
		c.Status(204)
	})
}
func (a api) listTokens(c *gin.Context) {
	rows, e := a.pool.Query(c.Request.Context(), `SELECT t.id::text,t.name,t.prefix,t.scopes,t.created_at,t.expires_at,t.revoked_at,t.last_used_at,coalesce((SELECT array_agg(root_id::text ORDER BY root_id) FROM api_token_roots WHERE token_id=t.id),'{}') AS roots FROM api_tokens t WHERE t.user_id=$1 ORDER BY created_at DESC`, c.MustGet("admin").(db.AdminRow).ID)
	if failed(c, e) {
		return
	}
	v, e := pgx.CollectRows(rows, pgx.RowToMap)
	if !failed(c, e) {
		c.JSON(200, v)
	}
}
func (a api) createToken(c *gin.Context) {
	var in struct {
		Name   string   `json:"name"`
		Days   int      `json:"days"`
		Scopes []string `json:"scopes"`
		Roots  []string `json:"roots"`
	}
	if c.ShouldBindJSON(&in) != nil || len([]rune(strings.TrimSpace(in.Name))) < 1 || len([]rune(in.Name)) > 80 || in.Days < 1 || in.Days > 365 || len(in.Scopes) == 0 || len(in.Scopes) > 6 || len(in.Roots) > 200 {
		fail(c, 400, "请填写令牌名称、1至365天有效期及操作范围")
		return
	}
	seen := map[string]bool{}
	for _, s := range in.Scopes {
		if !tokenScopes[s] || seen[s] {
			fail(c, 400, "令牌范围无效或重复")
			return
		}
		seen[s] = true
		if (s == "tasks:read" || s == "scan:write") && c.GetString("role") == "reader" {
			fail(c, 403, "普通读者不能创建管理任务令牌")
			return
		}
	}
	seen = map[string]bool{}
	for _, id := range in.Roots {
		if seen[id] {
			fail(c, 400, "资源库重复")
			return
		}
		seen[id] = true
		if !a.allowObject(c, "root", id) {
			return
		}
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	u := c.MustGet("admin").(db.AdminRow)
	_, e = tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, u.ID)
	if failed(c, e) {
		return
	}
	var n int
	e = tx.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>now()`, u.ID).Scan(&n)
	if failed(c, e) {
		return
	}
	if n >= 30 {
		fail(c, 409, "最多保留30个有效令牌，请先撤销不用的令牌")
		return
	}
	secret := "cs_" + rand.Text() + rand.Text()
	var id string
	e = tx.QueryRow(ctx, `INSERT INTO api_tokens(user_id,name,digest,prefix,scopes,expires_at) VALUES($1,$2,$3,$4,$5,now()+make_interval(days=>$6)) RETURNING id::text`, u.ID, strings.TrimSpace(in.Name), digest(secret), secret[:11], in.Scopes, in.Days).Scan(&id)
	if failed(c, e) {
		return
	}
	for _, root := range in.Roots {
		_, e = tx.Exec(ctx, `INSERT INTO api_token_roots(token_id,root_id) VALUES($1::uuid,$2::uuid)`, id, root)
		if failed(c, e) {
			return
		}
	}
	if failed(c, audit(ctx, tx, u.ID, "token.create", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(201, gin.H{"id": id, "token": secret, "notice": "令牌仅展示一次，请妥善保存"})
}

// A small helper for MCP resources: content stays structured, with no secret values.
func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }
