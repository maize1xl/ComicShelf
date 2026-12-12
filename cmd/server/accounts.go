package main

import (
	"comicshelf/internal/db"
	"context"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
	"slices"
	"strconv"
	"strings"
)

type sqlExec interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func uidText(id pgtype.UUID) string {
	b := id.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
func shortAgent(s string) string {
	r := []rune(s)
	if len(r) > 300 {
		r = r[:300]
	}
	return strings.ReplaceAll(string(r), "\x00", "")
}
func audit(ctx context.Context, q sqlExec, user pgtype.UUID, action, target string) error {
	_, e := q.Exec(ctx, `INSERT INTO security_events(actor,action,target) VALUES($1,$2,$3)`, user, action, target)
	return e
}
func passwordOK(s string) bool {
	return len([]rune(s)) >= 6 && len(s) <= 72 && !strings.ContainsRune(s, 0)
}
func (a api) accounts(g *gin.RouterGroup) {
	g.GET("/users", a.listUsers)
	g.POST("/users", a.createUser)
	g.PUT("/users/:id", a.updateUser)
	g.GET("/security/events", func(c *gin.Context) {
		before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
		kind := c.Query("kind")
		if err != nil || before < 0 || (kind != "" && kind != "tasks" && kind != "accounts") {
			fail(c, 400, "审计筛选条件无效")
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT s.id,s.action,s.target,s.created_at,coalesce(u.username,'系统') AS actor FROM security_events s LEFT JOIN users u ON u.id=s.actor WHERE ($1::bigint=0 OR s.id<$1) AND ($2='' OR ($2='tasks')=(s.action LIKE 'task.%' OR s.action LIKE 'schedule.%')) ORDER BY s.id DESC LIMIT 100`, before, kind)
		if failed(c, e) {
			return
		}
		v, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, v)
		}
	})
	g.GET("/account", a.account)
	g.PUT("/account/profile", a.profile)
	g.PUT("/account/password", a.changePassword)
	g.POST("/account/sessions/:id/revoke", a.revokeSession)
	g.POST("/account/identities/:id/unlink", a.unlinkIdentity)
}
func (a api) listUsers(c *gin.Context) {
	rows, e := a.pool.Query(c.Request.Context(), `SELECT u.id::text,u.username,u.display_name,CASE WHEN u.is_admin THEN 'admin' ELSE u.role END AS role,u.enabled,u.revision,u.created_at,(u.password_hash<>'!') AS has_password,coalesce((SELECT jsonb_agg(root_id::text ORDER BY root_id) FROM user_library_access WHERE user_id=u.id),'[]'::jsonb) AS roots,(SELECT count(*) FROM user_identities WHERE user_id=u.id) AS identities FROM users u ORDER BY u.created_at,u.id`)
	if failed(c, e) {
		return
	}
	v, e := pgx.CollectRows(rows, pgx.RowToMap)
	if !failed(c, e) {
		c.JSON(200, v)
	}
}

type userEdit struct {
	Username    string   `json:"username"`
	DisplayName string   `json:"display_name"`
	Password    string   `json:"password"`
	Role        string   `json:"role"`
	Enabled     bool     `json:"enabled"`
	Revision    int64    `json:"revision"`
	Roots       []string `json:"roots"`
}

func validUser(v *userEdit, create bool) bool {
	v.Username = strings.TrimSpace(v.Username)
	v.DisplayName = strings.TrimSpace(v.DisplayName)
	if !personalText(v.DisplayName, 80) || !slices.Contains([]string{"admin", "librarian", "reader"}, v.Role) || len(v.Roots) > 256 {
		return false
	}
	if create && (v.Username == "" || !personalText(v.Username, 48) || !passwordOK(v.Password)) {
		return false
	}
	if v.Password != "" && !passwordOK(v.Password) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range v.Roots {
		if !validUUID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
func grants(ctx context.Context, tx pgx.Tx, id string, roots []string) error {
	_, e := tx.Exec(ctx, `DELETE FROM user_library_access WHERE user_id=$1::uuid`, id)
	if e != nil {
		return e
	}
	for _, r := range roots {
		_, e = tx.Exec(ctx, `INSERT INTO user_library_access(user_id,root_id) VALUES($1::uuid,$2::uuid)`, id, r)
		if e != nil {
			return e
		}
	}
	return nil
}
func accountError(c *gin.Context, e error) bool {
	var p *pgconn.PgError
	if errors.As(e, &p) && (p.Code == "23505" || p.Code == "23503") {
		fail(c, 409, "账号已存在或资源库已变化，请刷新后重试")
		return true
	}
	return failed(c, e)
}
func (a api) createUser(c *gin.Context) {
	var v userEdit
	if c.ShouldBindJSON(&v) != nil || !validUser(&v, true) {
		fail(c, 400, "请检查账号、密码、角色及资源库授权")
		return
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(v.Password), 12)
	if failed(c, e) {
		return
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var id string
	e = tx.QueryRow(ctx, `INSERT INTO users(username,display_name,password_hash,role,is_admin,enabled) VALUES($1,$2,$3,$4,$5,$6) RETURNING id::text`, v.Username, v.DisplayName, string(hash), v.Role, v.Role == "admin", v.Enabled).Scan(&id)
	if accountError(c, e) || accountError(c, grants(ctx, tx, id, v.Roots)) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "user.create", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(201, gin.H{"id": id})
}
func (a api) updateUser(c *gin.Context) {
	id := c.Param("id")
	var v userEdit
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil || !validUser(&v, false) || v.Revision < 1 {
		fail(c, 400, "请检查用户设置")
		return
	}
	hash := ""
	if v.Password != "" {
		b, e := bcrypt.GenerateFromPassword([]byte(v.Password), 12)
		if failed(c, e) {
			return
		}
		hash = string(b)
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(318704060)`)
	if failed(c, e) {
		return
	}
	var rev int64
	var oldHash, oldRole string
	var enabled bool
	e = tx.QueryRow(ctx, `SELECT revision,password_hash,CASE WHEN is_admin THEN 'admin' ELSE role END,enabled FROM users WHERE id=$1::uuid FOR UPDATE`, id).Scan(&rev, &oldHash, &oldRole, &enabled)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "用户不存在")
		return
	}
	if failed(c, e) {
		return
	}
	if rev != v.Revision {
		fail(c, 409, "用户设置已改变，请刷新")
		return
	}
	if oldRole == "admin" && enabled && oldHash != "!" && (!v.Enabled || v.Role != "admin") {
		var n int
		e = tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE id<>$1::uuid AND enabled AND is_admin AND password_hash<>'!'`, id).Scan(&n)
		if failed(c, e) {
			return
		}
		if n == 0 {
			fail(c, 409, "必须保留至少一个可用的本地管理员")
			return
		}
	}
	_, e = tx.Exec(ctx, `UPDATE users SET display_name=$2,role=$3,is_admin=$4,enabled=$5,password_hash=CASE WHEN $6='' THEN password_hash ELSE $6 END,revision=revision+1 WHERE id=$1::uuid`, id, v.DisplayName, v.Role, v.Role == "admin", v.Enabled, hash)
	if failed(c, e) || accountError(c, grants(ctx, tx, id, v.Roots)) {
		return
	}
	if hash != "" || !v.Enabled {
		_, e = tx.Exec(ctx, `UPDATE api_tokens SET revoked_at=now() WHERE user_id=$1::uuid AND revoked_at IS NULL`, id)
		if failed(c, e) {
			return
		}
	}
	_, e = tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id=$1::uuid`, id)
	if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "user.update_and_revoke", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}
func (a api) account(c *gin.Context) {
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	var name string
	var has bool
	e := a.pool.QueryRow(ctx, `SELECT display_name,password_hash<>'!' FROM users WHERE id=$1`, user).Scan(&name, &has)
	if failed(c, e) {
		return
	}
	rows, e := a.pool.Query(ctx, `SELECT id::text,created_at,expires_at,user_agent,auth_method,(digest=$2) AS current FROM user_sessions WHERE user_id=$1 AND expires_at>now() ORDER BY created_at DESC`, user, session(c))
	if failed(c, e) {
		return
	}
	sessions, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(ctx, `SELECT id::text,issuer,subject,created_at FROM user_identities WHERE user_id=$1 ORDER BY created_at`, user)
	if failed(c, e) {
		return
	}
	identities, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	var oidc bool
	e = a.pool.QueryRow(ctx, `SELECT enabled FROM oidc_settings`).Scan(&oidc)
	if failed(c, e) {
		return
	}
	c.JSON(200, gin.H{"display_name": name, "has_password": has, "sessions": sessions, "identities": identities, "oidc_enabled": oidc})
}
func (a api) profile(c *gin.Context) {
	var v struct {
		Name string `json:"display_name"`
	}
	if c.ShouldBindJSON(&v) != nil || !personalText(v.Name, 80) {
		fail(c, 400, "昵称最多80个字符")
		return
	}
	_, e := a.pool.Exec(c.Request.Context(), `UPDATE users SET display_name=$2,revision=revision+1 WHERE id=$1`, c.MustGet("admin").(db.AdminRow).ID, strings.TrimSpace(v.Name))
	if !failed(c, e) {
		c.Status(204)
	}
}
func (a api) changePassword(c *gin.Context) {
	var v struct {
		Current  string `json:"current_password"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&v) != nil || !passwordOK(v.Password) {
		fail(c, 400, "密码至少6个字符，最多72字节")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	var old string
	e := a.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1`, user).Scan(&old)
	if failed(c, e) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(old), []byte(v.Current)) != nil {
		fail(c, 403, "当前本地密码不正确")
		return
	}
	b, e := bcrypt.GenerateFromPassword([]byte(v.Password), 12)
	if failed(c, e) {
		return
	}
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, `UPDATE users SET password_hash=$2,revision=revision+1 WHERE id=$1 AND password_hash=$3 AND enabled`, user, string(b), old)
	if failed(c, e) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "账号状态已更新，请重新登录")
		return
	}
	_, e = tx.Exec(ctx, `UPDATE api_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, user)
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id=$1`, user)
	if failed(c, e) || failed(c, audit(ctx, tx, user, "account.password", uidText(user))) || failed(c, tx.Commit(ctx)) {
		return
	}
	cookie(c, "", -1)
	c.Status(204)
}
func (a api) revokeSession(c *gin.Context) {
	id := c.Param("id")
	if !validUUID(id) {
		fail(c, 400, "无效会话")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var current bool
	e = tx.QueryRow(ctx, `DELETE FROM user_sessions WHERE user_id=$1 AND id=$2::uuid RETURNING digest=$3`, user, id, session(c)).Scan(&current)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 404, "会话不存在")
		return
	}
	if failed(c, e) || failed(c, audit(ctx, tx, user, "session.revoke", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	if current {
		cookie(c, "", -1)
	}
	c.Status(204)
}
func (a api) unlinkIdentity(c *gin.Context) {
	id := c.Param("id")
	var v struct {
		Password string `json:"password"`
	}
	if !validUUID(id) || c.ShouldBindJSON(&v) != nil {
		fail(c, 400, "无效请求")
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	var hash string
	e = tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1 AND enabled FOR UPDATE`, user).Scan(&hash)
	if failed(c, e) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(v.Password)) != nil {
		fail(c, 403, "解除绑定需验证本地密码；无本地密码请联系管理员")
		return
	}
	tag, e := tx.Exec(ctx, `DELETE FROM user_identities WHERE id=$1::uuid AND user_id=$2`, id, user)
	if failed(c, e) {
		return
	}
	if tag.RowsAffected() == 0 {
		fail(c, 404, "身份不存在")
		return
	}
	_, e = tx.Exec(ctx, `DELETE FROM user_sessions WHERE user_id=$1 AND auth_method='oidc'`, user)
	if failed(c, e) || failed(c, audit(ctx, tx, user, "identity.unlink", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}
