package main

import (
	"comicshelf/internal/db"
	"crypto/sha256"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"net/url"
	"strings"
)

type readerSettings struct {
	Komga    bool   `json:"komga"`
	Atom     bool   `json:"atom"`
	JSON     bool   `json:"json"`
	Download bool   `json:"download"`
	Origin   string `json:"origin"`
}

func (a api) readerAdmin(g *gin.RouterGroup) {
	r := g.Group("/operations/readers", systemOnly)
	r.GET("", func(c *gin.Context) {
		ctx := c.Request.Context()
		var s readerSettings
		var users, devices, visits []map[string]any
		if failed(c, a.pool.QueryRow(ctx, `SELECT readers FROM nas_settings`).Scan(&s)) {
			return
		}
		get := func(q string, dest *[]map[string]any) bool {
			rows, e := a.pool.Query(ctx, q)
			if failed(c, e) {
				return false
			}
			*dest, e = pgx.CollectRows(rows, pgx.RowToMap)
			return !failed(c, e)
		}
		if !get(`SELECT id::text,username,reader_access FROM users ORDER BY username`, &users) || !get(`SELECT d.id::text,u.username,d.protocol,d.client,d.last_seen,d.blocked FROM reader_devices d JOIN users u ON u.id=d.user_id ORDER BY last_seen DESC`, &devices) || !get(`SELECT e.occurred,u.username,d.client,e.message,e.level FROM app_events e JOIN reader_devices d ON d.id=e.device JOIN users u ON u.id=d.user_id ORDER BY e.id DESC LIMIT 50`, &visits) {
			return
		}
		c.JSON(200, gin.H{"settings": s, "users": users, "devices": devices, "visits": visits})
	})
	r.PUT("", func(c *gin.Context) {
		var s readerSettings
		if c.ShouldBindJSON(&s) != nil {
			fail(c, 400, "设置无效")
			return
		}
		s.Origin = strings.TrimSuffix(strings.TrimSpace(s.Origin), "/")
		if s.Origin != "" {
			u, e := url.Parse(s.Origin)
			if e != nil || len(s.Origin) > 512 || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" || u.Scheme+"://"+u.Host != s.Origin {
				fail(c, 400, "请输入仅含协议、域名和可选端口的地址")
				return
			}
		}
		_, e := a.pool.Exec(c.Request.Context(), `UPDATE nas_settings SET readers=$1`, s)
		if !failed(c, e) {
			c.Status(204)
		}
	})
	r.POST("/:id/:action", func(c *gin.Context) {
		ctx := c.Request.Context()
		id, action := c.Param("id"), c.Param("action")
		if !validUUID(id) {
			fail(c, 400, "编号无效")
			return
		}
		tx, e := a.pool.Begin(ctx)
		if failed(c, e) {
			return
		}
		defer tx.Rollback(ctx)
		var found string
		switch action {
		case "enable", "disable":
			e = tx.QueryRow(ctx, `WITH changed AS (UPDATE users SET reader_access=$2 WHERE id=$1::uuid RETURNING id), revoked AS (UPDATE reader_devices SET generation=generation+1 WHERE user_id IN (SELECT id FROM changed)) SELECT id::text FROM changed`, id, action == "enable").Scan(&found)
		case "block", "allow", "logout":
			e = tx.QueryRow(ctx, `UPDATE reader_devices SET generation=generation+1,blocked=CASE WHEN $2::text='logout' THEN blocked ELSE $2='block' END WHERE id=$1::uuid RETURNING id::text`, id, action).Scan(&found)
		default:
			fail(c, 400, "操作无效")
			return
		}
		if e == pgx.ErrNoRows {
			fail(c, 404, "记录不存在")
			return
		}
		if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "reader."+action, id)) || failed(c, tx.Commit(ctx)) {
			return
		}
		c.Status(204)
	})
}
func (a api) readerDevice(c *gin.Context, proof *komgaProof, session bool) bool {
	ctx := c.Request.Context()
	user := c.MustGet("admin").(db.AdminRow).ID
	var s readerSettings
	var enabled bool
	if failed(c, a.pool.QueryRow(ctx, `SELECT readers,reader_access FROM nas_settings CROSS JOIN users WHERE users.id=$1`, user).Scan(&s, &enabled)) {
		return false
	}
	p := c.FullPath()
	protocol := "OPDS"
	allowed := s.Atom
	switch {
	case p == "/komga" || strings.HasPrefix(p, "/komga/"):
		protocol = "Komga"
		allowed = s.Komga
	case p == opdsJSON || strings.HasSuffix(p, "/manifest"):
		allowed = s.JSON
	case strings.HasPrefix(p, "/opds/books/"):
		allowed = s.JSON || s.Atom
	case strings.HasSuffix(p, "/file"):
		allowed = s.Atom && s.Download
	}
	c.Set("reader_download", s.Download)
	c.Set("reader_divina", s.JSON)
	if !enabled || !allowed {
		fail(c, 403, "该阅读方式已停用")
		return false
	}
	ua := c.Request.UserAgent()
	label := "通用客户端"
	for _, v := range []string{"Koharia", "Mihon", "TachiyomiSY", "Tachiyomi", "Panels", "Paperback", "KOReader", "Chunky", "Thorium", "Kavita", "OkHttp", "Mozilla"} {
		if strings.Contains(strings.ToLower(ua), strings.ToLower(v)) {
			label = v
			break
		}
	}
	fingerprint := sha256.Sum256([]byte(ua + "\x00" + c.GetHeader("X-Device-ID")))
	client := fmt.Sprintf("%s · %x", label, fingerprint[:8])
	var id string
	var blocked bool
	var gen int64
	e := a.pool.QueryRow(ctx, `WITH recent AS (SELECT id::text,blocked,generation FROM reader_devices WHERE user_id=$1 AND protocol=$2 AND client=$3 AND last_seen>now()-interval '15 seconds'),
 touched AS (INSERT INTO reader_devices(user_id,protocol,client) SELECT $1,$2,$3 WHERE NOT EXISTS(SELECT FROM recent) ON CONFLICT(user_id,protocol,client) DO UPDATE SET last_seen=now() RETURNING id::text,blocked,generation)
 SELECT * FROM recent UNION ALL SELECT * FROM touched`, user, protocol, client).Scan(&id, &blocked, &gen)
	if failed(c, e) {
		return false
	}
	c.Set("device", id)
	if blocked {
		fail(c, 403, "客户端已被禁用")
		return false
	}
	if session && (proof.device != id || proof.generation != gen) {
		fail(c, 401, "请重新登录")
		return false
	}
	proof.device = id
	proof.generation = gen
	return true
}
