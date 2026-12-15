package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
)

// Separate from Web sessions. Proofs are process-local and bound to the current password hash.
type komgaProof struct {
	user, hash, device string
	generation         int64
	until              time.Time
}
type komgaAuth struct {
	sync.Mutex
	secret []byte
	proofs map[string]komgaProof
	limit  *rate.Limiter
}

func (k *komgaAuth) store(key string, p komgaProof) {
	k.Lock()
	defer k.Unlock()
	if len(k.proofs) >= 2048 {
		for id, v := range k.proofs {
			if time.Now().After(v.until) {
				delete(k.proofs, id)
			}
		}
	}
	if len(k.proofs) >= 2048 {
		for id := range k.proofs {
			delete(k.proofs, id)
			break
		}
	}
	k.proofs[key] = p
}
func (k *komgaAuth) key(kind, value string) string {
	h := hmac.New(sha256.New, k.secret)
	h.Write([]byte(kind + value))
	return string(h.Sum(nil))
}
func (k *komgaAuth) authenticate(a api) gin.HandlerFunc {
	guard := http.NewCrossOriginProtection()
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if guard.Check(c.Request) != nil {
			fail(c, 403, "请求来源无效")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
		deny := func() {
			c.Header("WWW-Authenticate", `Basic realm="ComicShelf Readers", charset="UTF-8"`)
			fail(c, 401, "账号或密码无效")
		}
		token := c.GetHeader("X-Auth-Token")
		if token == "" {
			token, _ = c.Cookie("KOMGA-SESSION")
		}
		sessionKey := k.key("session:", token)
		key := sessionKey
		name, pass, basic := c.Request.BasicAuth()
		if c.GetHeader("Authorization") != "" {
			if !basic || !utf8.ValidString(name) || strings.ContainsRune(name, 0) || len([]rune(name)) > 48 || len(pass) > 72 || len([]rune(pass)) < 6 {
				deny()
				return
			}
			key = k.key("basic:", c.GetHeader("Authorization"))
		}
		k.Lock()
		proof, ok := k.proofs[key]
		k.Unlock()
		if !ok || time.Now().After(proof.until) {
			if !basic {
				deny()
				return
			}
			if !k.limit.Allow() {
				fail(c, 429, "登录尝试过于频繁")
				return
			}
			cred, err := a.q.Credentials(ctx, strings.TrimSpace(name))
			if err != nil && !errors.Is(err, pgx.ErrNoRows) && failed(c, err) {
				return
			}
			if err != nil || bcrypt.CompareHashAndPassword([]byte(cred.PasswordHash), []byte(pass)) != nil {
				deny()
				return
			}
			proof = komgaProof{user: cred.ID.String(), hash: cred.PasswordHash, until: time.Now().Add(5 * time.Minute)}
			k.store(key, proof)
		}
		var user db.AdminRow
		var role, display string
		err := a.pool.QueryRow(ctx, `SELECT id,username,CASE WHEN is_admin THEN 'admin' ELSE role END,display_name FROM users WHERE id=$1::uuid AND enabled AND password_hash=$2`, proof.user, proof.hash).Scan(&user.ID, &user.Username, &role, &display)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && basic && strings.TrimSpace(name) != user.Username {
			deny()
			return
		}
		if failed(c, err) {
			return
		}
		a.loadPrincipal(c, user, role, display)
		if c.IsAborted() {
			return
		}
		if !a.readerDevice(c, &proof, !basic) {
			return
		}
		switch c.FullPath() {
		case "/komga/api/v1/login/set-cookie", "/komga/api/v2/users/me", "/komga/api/v1/users/me":
			if c.Request.Method == http.MethodHead {
				break
			}
			if basic {
				token = rand.Text()
				proof.until = time.Now().Add(12 * time.Hour)
				k.store(k.key("session:", token), proof)
			}
			c.Header("X-Auth-Token", token)
			c.SetSameSite(http.SameSiteStrictMode)
			c.SetCookie("KOMGA-SESSION", token, 43200, "/komga", "", secureTransport(c), true)
		case "/komga/api/logout":
			k.Lock()
			delete(k.proofs, sessionKey)
			k.Unlock()
			c.SetCookie("KOMGA-SESSION", "", -1, "/komga", "", secureTransport(c), true)
		}
		c.Next()
	}
}

// Reader apps often check a URL with HEAD before opening it. Reuse the GET
// handler so permissions, missing resources and Content-Type stay identical.
// net/http suppresses the response body on HEAD.
type readerRoutes struct{ *gin.RouterGroup }

func (g readerRoutes) GET(path string, handler gin.HandlerFunc) {
	g.RouterGroup.GET(path, handler)
	g.HEAD(path, handler)
}

func (a api) readerProtocols(r *gin.Engine) {
	k := &komgaAuth{secret: []byte(rand.Text()), proofs: make(map[string]komgaProof), limit: rate.NewLimiter(2, 16)}
	login := k.authenticate(a)
	a.opdsReaders(r, login)
	g := readerRoutes{r.Group("/komga", login)}
	v := readerRoutes{g.Group("/api/v1")}
	me := func(c *gin.Context) {
		u := c.MustGet("admin").(db.AdminRow)
		roots, _ := c.Get("roots")
		c.JSON(200, gin.H{"id": u.ID.String(), "email": u.Username, "roles": []string{"USER", "PAGE_STREAMING"}, "sharedAllLibraries": c.GetString("role") == "admin", "sharedLibrariesIds": roots, "labelsAllow": []string{}, "labelsExclude": []string{}})
	}
	g.GET("/api/v2/users/me", me)
	v.GET("/users/me", me)
	info := func(c *gin.Context) { c.JSON(200, gin.H{"build": gin.H{"name": "ComicShelf", "version": appVersion}}) }
	g.GET("", info)
	g.GET("/", info)
	g.GET("/actuator/info", info)
	g.GET("/actuator/health", func(c *gin.Context) { c.JSON(200, gin.H{"status": "UP"}) })
	empty := func(c *gin.Context) { c.Status(204) }
	v.GET("/login/set-cookie", empty)
	v.POST("/login/set-cookie", empty)
	g.POST("/api/logout", empty)
	a.komgaClientRoutes(v)
	v.GET("/libraries", a.komgaLibraries)
	v.GET("/libraries/:id", a.komgaLibraries)
	for _, kind := range []string{"series", "books"} {
		p := "/" + kind
		list := a.komgaList(kind == "series")
		v.GET(p, list)
		v.GET(p+"/:id", list)
		v.GET(p+"/latest", list)
		v.POST(p+"/list", list)
		v.GET(p+"/:id/thumbnail", a.komgaMedia)
	}
	v.GET("/series/new", a.komgaList(true))
	v.GET("/series/updated", a.komgaList(true))
	v.GET("/books/new", a.komgaList(false))
	v.GET("/books/updated", a.komgaList(false))
	v.GET("/books/ondeck", a.komgaList(false))
	v.GET("/series/:id/books", a.komgaList(false))
	v.GET("/books/:id/pages", a.komgaMedia)
	v.GET("/books/:id/pages/:page", a.komgaMedia)
	v.GET("/books/:id/pages/:page/thumbnail", a.komgaMedia)
	v.PATCH("/books/:id/read-progress", a.komgaMedia)
	v.DELETE("/books/:id/read-progress", a.komgaMedia)
}
func (a api) komgaLibraries(c *gin.Context) {
	id := c.Param("id")
	rows, err := a.pool.Query(c.Request.Context(), `SELECT r.id::text,l.name FROM library_roots r JOIN libraries l ON l.id=r.library_id WHERE `+scopeSQL(c, "r.id")+` AND ($1='' OR r.id::text=$1) ORDER BY l.name,r.id`, id)
	if failed(c, err) {
		return
	}
	defer rows.Close()
	out := []gin.H{}
	for rows.Next() {
		var root, name string
		if failed(c, rows.Scan(&root, &name)) {
			return
		}
		item := gin.H{"id": root, "name": name, "root": "", "scanInterval": "DISABLED", "seriesCover": "FIRST", "scanDirectoryExclusions": []string{}, "scanCbx": true, "scanPdf": true, "oneshotsDirectory": ""}
		for _, key := range strings.Fields("analyzeDimensions convertToCbz emptyTrashAfterScan hashFiles hashKoreader hashPages importBarcodeIsbn importComicInfoBook importComicInfoCollection importComicInfoReadList importComicInfoSeries importComicInfoSeriesAppendVolume importEpubBook importEpubSeries importLocalArtwork importMylarSeries repairExtensions scanEpub scanForceModifiedTime scanOnStartup unavailable") {
			item[key] = false
		}
		out = append(out, item)
	}
	if failed(c, rows.Err()) {
		return
	}
	if id != "" {
		if len(out) == 0 {
			fail(c, 404, "资源库不存在")
			return
		}
		c.JSON(200, out[0])
		return
	}
	c.JSON(200, out)
}
