package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"comicshelf"
	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
)

type api struct {
	pool   *pgxpool.Pool
	q      *db.Queries
	key    string
	limit  *rate.Limiter
	images *imageCache
}

func fail(c *gin.Context, status int, msg string) { c.AbortWithStatusJSON(status, gin.H{"error": msg}) }
func failed(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	fail(c, 503, "服务暂不可用，请稍后重试")
	return true
}
func digest(s string) []byte        { sum := sha256.Sum256([]byte(s)); return sum[:] }
func session(c *gin.Context) []byte { v, _ := c.Cookie("cs_session"); return digest(v) }
func cookie(c *gin.Context, value string, age int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("cs_session", value, age, "/", "", secureTransport(c), true)
}
func securityHeaders(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	// Local avatar previews use FileReader data URLs. Keep scripts and all
	// other resources restricted to the application origin.
	c.Header("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
}
func router(pool *pgxpool.Pool, key string) http.Handler {
	return routerWithCache(pool, key, nil)
}
func routerWithCache(pool *pgxpool.Pool, key string, backend imageBackend) http.Handler {
	a := api{pool: pool, q: db.New(pool), key: key, limit: rate.NewLimiter(1, 10)}
	a.images = newImageCache(a.safeCachePath())
	a.images.backend = backend
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(requestEvent)
	r.Use(gin.CustomRecovery(func(c *gin.Context, _ any) { fail(c, 500, "请求处理失败") }))
	r.SetTrustedProxies(nil)
	r.Use(securityHeaders)
	a.readerProtocols(r)
	dist, _ := fs.Sub(comicshelf.Assets, "web/dist")
	assets, _ := fs.Sub(dist, "assets")
	r.Group("/assets", assetHeaders(assets)).StaticFS("", http.FS(assets))
	r.GET("/", a.indexHandler(dist))
	r.GET("/live", func(c *gin.Context) { c.JSON(200, gin.H{"status": "alive"}) })
	r.GET("/health", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if !failed(c, pool.Ping(ctx)) {
			c.JSON(200, gin.H{"status": "ok", "version": appVersion})
		}
	})
	v := r.Group("/api/v1", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		mediaHeaders(c)
		limit := int64(8192)
		if c.Request.Method == "PUT" && (strings.HasPrefix(c.FullPath(), "/api/v1/shelf/") || c.FullPath() == "/api/v1/account/avatar") {
			limit = 3 << 20
		}
		if c.Request.Method == "PUT" && c.FullPath() == "/api/v1/settings/background" {
			limit = 12 << 20
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		if c.Request.Method != "GET" && (c.GetHeader("X-ComicShelf") != "1" || c.ContentType() != "application/json") {
			fail(c, 403, "请求格式无效")
			return
		}
		timeout := 10 * time.Second
		if strings.HasPrefix(c.FullPath(), "/api/v1/sources/") || strings.HasPrefix(c.FullPath(), "/api/v1/shelf/") || strings.HasPrefix(c.FullPath(), "/api/v1/pt/") {
			timeout = 30 * time.Second
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	v.GET("/status", func(c *gin.Context) {
		ready, err := a.q.Initialized(c.Request.Context())
		if !failed(c, err) {
			c.JSON(200, gin.H{"initialized": ready})
		}
	})
	v.POST("/setup", a.auth(true))
	v.POST("/login", a.auth(false))
	a.oidcPublic(v)
	admin := v.Group("", a.authenticate, a.authorize, a.externalAudit)
	a.accounts(admin)
	a.avatars(admin)
	a.backgrounds(admin)
	a.integrations(admin)
	a.pt(admin)
	a.ptSites(admin)
	a.ptRuleRoutes(admin)
	a.metadata(admin)
	a.classification(admin)
	a.aiRoutes(admin)
	a.cookieConfig(admin)
	a.search(admin)
	a.notices(admin)
	a.pushRoutes(admin)
	admin.GET("/sources/:id/text", a.bookText)
	admin.POST("/sources/:id/text", a.bookText)
	admin.DELETE("/sources/:id/text", a.bookText)
	a.followRoutes(admin)
	a.cacheManagement(admin)
	a.operations(admin)
	a.oidcAdmin(admin)
	admin.GET("/me", func(c *gin.Context) {
		u := c.MustGet("admin").(db.AdminRow)
		var avatarVersion string
		if failed(c, a.pool.QueryRow(c.Request.Context(), `SELECT coalesce((SELECT revision FROM user_avatars WHERE user_id=$1),'')`, u.ID).Scan(&avatarVersion)) {
			return
		}
		c.JSON(200, gin.H{"id": u.ID, "username": u.Username, "role": c.GetString("role"), "display_name": c.GetString("display_name"), "avatar_version": avatarVersion})
	})
	admin.GET("/appearance", func(c *gin.Context) {
		s, e := a.q.Settings(c.Request.Context())
		if !failed(c, e) {
			c.JSON(200, gin.H{"site_name": s.SiteName, "theme": s.Theme})
		}
	})
	admin.POST("/logout", func(c *gin.Context) {
		if !failed(c, a.q.Logout(c.Request.Context(), session(c))) {
			cookie(c, "", -1)
			c.Status(204)
		}
	})
	admin.GET("/settings", func(c *gin.Context) {
		s, err := a.q.Settings(c.Request.Context())
		if !failed(c, err) {
			c.JSON(200, s)
		}
	})
	admin.PUT("/settings", a.save)
	admin.GET("/settings/ocr", a.ocrSettings)
	admin.PUT("/settings/ocr", a.ocrSettings)
	admin.GET("/settings/cdn", a.cdnSettings)
	admin.PUT("/settings/cdn", a.cdnSettings)
	admin.GET("/history", func(c *gin.Context) {
		h, err := a.q.History(c.Request.Context())
		if !failed(c, err) {
			c.JSON(200, h)
		}
	})
	admin.GET("/operations/logs", liveLogs.serve)
	admin.GET("/operations/logs/history", systemOnly, a.eventHistory)
	admin.PUT("/operations/logs/history", systemOnly, a.eventHistory)
	a.readerAdmin(admin)
	a.libraries(admin)
	a.mountMCP(r)
	spec := openAPISpec(r.Routes())
	v.GET("/openapi.json", func(c *gin.Context) { c.JSON(200, spec) })
	return r
}
func (a api) auth(setup bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		ready, err := a.q.Initialized(ctx)
		if failed(c, err) {
			return
		}
		if ready == setup {
			fail(c, 409, "初始化状态已改变，请刷新页面")
			return
		}
		if !a.limit.Allow() {
			fail(c, 429, "尝试过于频繁，请稍后重试")
			return
		}
		var p struct{ Username, Password, Key string }
		if c.ShouldBindJSON(&p) != nil {
			fail(c, 400, "请检查输入")
			return
		}
		p.Username = strings.TrimSpace(p.Username)
		if setup && (len(a.key) < 16 || subtle.ConstantTimeCompare(digest(p.Key), digest(a.key)) != 1) {
			fail(c, 403, "初始化密钥无效")
			return
		}
		if len(p.Username) == 0 || len([]rune(p.Username)) > 48 || len([]rune(p.Password)) < 6 || len(p.Password) > 72 {
			fail(c, 400, "账号限 1–48 字，密码至少 6 个字符且不超过 72 字节")
			return
		}
		var user db.CredentialsRow
		if setup {
			hash, err := bcrypt.GenerateFromPassword([]byte(p.Password), 12)
			if failed(c, err) {
				return
			}
			user.PasswordHash = string(hash)
		} else {
			user, err = a.q.Credentials(ctx, p.Username)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				failed(c, err)
				return
			}
			if err != nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(p.Password)) != nil {
				fail(c, 401, "账号或密码错误")
				return
			}
		}
		tx, err := a.pool.Begin(ctx)
		if failed(c, err) {
			return
		}
		defer tx.Rollback(ctx)
		q := a.q.WithTx(tx)
		if setup {
			user.ID, err = q.CreateAdmin(ctx, db.CreateAdminParams{Username: p.Username, PasswordHash: user.PasswordHash})
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				fail(c, 409, "管理员已创建")
				return
			}
			if failed(c, err) {
				return
			}
			n, err := q.Claim(ctx, user.ID)
			if failed(c, err) {
				return
			}
			if n != 1 {
				fail(c, 409, "管理员已创建")
				return
			}
			if failed(c, q.Record(ctx, user.ID)) {
				return
			}
		}
		if !setup {
			var hash string
			err = tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1 AND enabled FOR SHARE`, user.ID).Scan(&hash)
			if err != nil || hash != user.PasswordHash {
				fail(c, 401, "账号状态已改变，请重新登录")
				return
			}
		}
		var b [32]byte
		rand.Read(b[:])
		token := hex.EncodeToString(b[:])
		if failed(c, q.Logout(ctx, session(c))) || failed(c, q.NewSession(ctx, db.NewSessionParams{Digest: digest(token), UserID: user.ID})) {
			return
		}
		_, err = tx.Exec(ctx, `UPDATE user_sessions SET user_agent=$2 WHERE digest=$1`, digest(token), shortAgent(c.Request.UserAgent()))
		if failed(c, err) || failed(c, audit(ctx, tx, user.ID, "login.local", uidText(user.ID))) || failed(c, tx.Commit(ctx)) {
			return
		}
		cookie(c, token, 43200)
		c.Status(204)
	}
}
func (a api) save(c *gin.Context) {
	current, err := a.q.Settings(c.Request.Context())
	if failed(c, err) {
		return
	}
	// Older clients only submit site fields. Preserve current media preferences.
	p := db.SaveParams{CoverWidth: current.CoverWidth, CoverQuality: current.CoverQuality, PageWidth: current.PageWidth, PageQuality: current.PageQuality, Workers: current.Workers, MemoryMb: current.MemoryMb, DiskGb: current.DiskGb, AutoClean: current.AutoClean}
	if c.ShouldBindJSON(&p) != nil {
		fail(c, 400, "配置格式无效")
		return
	}
	if p.CoverWidth < 120 || p.CoverWidth > 960 || p.PageWidth < 640 || p.PageWidth > 4096 || p.CoverQuality < 40 || p.CoverQuality > 100 || p.PageQuality < 40 || p.PageQuality > 100 || p.Workers < 1 || p.Workers > 4 || p.MemoryMb < 0 || p.MemoryMb > 1024 || p.DiskGb < 0 || p.DiskGb > 100 {
		fail(c, 400, "请检查图片尺寸、质量、并发和缓存范围")
		return
	}
	p.SiteName = strings.TrimSpace(p.SiteName)
	if p.SiteName == "" || len([]rune(p.SiteName)) > 60 || (p.Theme != "system" && p.Theme != "light" && p.Theme != "dark") {
		fail(c, 400, "请检查站点名称和主题")
		return
	}
	ctx := c.Request.Context()
	tx, err := a.pool.Begin(ctx)
	if failed(c, err) {
		return
	}
	defer tx.Rollback(ctx)
	q := a.q.WithTx(tx)
	rev, err := q.Save(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, 409, "其他窗口已更新配置，请重新加载后再编辑")
		return
	}
	if failed(c, err) || failed(c, q.Record(ctx, c.MustGet("admin").(db.AdminRow).ID)) || failed(c, tx.Commit(ctx)) {
		return
	}
	p.Revision = rev
	c.JSON(200, p)
}
