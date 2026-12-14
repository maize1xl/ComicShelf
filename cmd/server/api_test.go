package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

func TestAvatarPreviewSecurityPolicy(t *testing.T) {
	r := gin.New()
	r.Use(securityHeaders)
	r.GET("/", func(c *gin.Context) { c.String(200, "avatar page") })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	policy := w.Header().Get("Content-Security-Policy")
	directives := map[string]string{}
	for _, directive := range strings.Split(policy, ";") {
		parts := strings.Fields(directive)
		if len(parts) > 0 {
			directives[parts[0]] = strings.Join(parts[1:], " ")
		}
	}
	if directives["img-src"] != "'self' data:" {
		t.Fatalf("local avatar preview blocked: %s", policy)
	}
	if directives["default-src"] != "'self'" || directives["frame-ancestors"] != "'none'" || directives["base-uri"] != "'none'" {
		t.Fatalf("unexpected security policy: %s", policy)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
}

func TestMissingDatabase(t *testing.T) {
	if _, err := open(context.Background(), "", ""); err == nil {
		t.Fatal("missing URL accepted")
	}
}

func TestFoundation(t *testing.T) {
	raw := os.Getenv("COMICSHELF_TEST_URL")
	if raw == "" {
		t.Skip("set COMICSHELF_TEST_URL to run PostgreSQL checks")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal("test database unavailable")
	}
	defer conn.Close(ctx)
	schema := "cs_test_" + strings.ToLower(rand.Text())
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid test URL")
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	key := rand.Text()
	p, err := open(ctx, u.String(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); (api{pool: p}).runTasks(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	h := router(p, key)
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-ComicShelf", "1")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	var cookie *http.Cookie
	check := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := call(method, path, body, cookie)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
		return w
	}
	if !strings.Contains(check("GET", "/", "", 200).Body.String(), "/assets/") {
		t.Fatal("missing embedded UI")
	}
	check("GET", "/health", "", 200)
	const api = "/api/v1/"
	if h := check("GET", api+"status?cs_static=asset", "", 200).Header(); h.Get("X-ComicShelf-Resource") != "" || h.Get("Cache-Control") != "no-store" {
		t.Fatal("query must not enable CDN caching")
	}
	if h := check("GET", api+"account/avatar?cs_static=asset", "", 401).Header(); h.Get("X-ComicShelf-Resource") != "avatar" || h.Get("CDN-Cache-Control") != "no-store" {
		t.Fatal("private asset headers")
	}
	if h := check("GET", "/assets/unknown-12345678.js", "", 404).Header(); h.Get("Cache-Control") != "no-store" {
		t.Fatal("asset error was cacheable")
	}
	_, tail, _ := strings.Cut(check("GET", "/", "", 200).Body.String(), `src="/assets/`)
	asset, _, _ := strings.Cut(tail, `"`)
	for _, method := range []string{"GET", "HEAD"} {
		if h := check(method, "/assets/"+asset, "", 200).Header(); h.Get("X-ComicShelf-Resource") != "asset" || !strings.Contains(h.Get("Cache-Control"), "immutable") {
			t.Fatal("public asset headers", h)
		}
	}
	check("POST", api+"personal/records/delete", `{"kind":"reading","items":[]}`, 401)
	check("GET", api+"appearance/background", "", 401)
	check("GET", api+"appearance/background/image", "", 401)
	check("PUT", api+"settings/background", `{}`, 401)
	check("GET", api+"account/avatar", "", 401)
	check("PUT", api+"account/avatar", `{}`, 401)
	check("GET", api+"personal", "", 401)
	check("PUT", api+"personal/preferences", "{}", 401)
	check("POST", api+"personal/bookmarks", "{}", 401)
	check("GET", api+"books/00000000-0000-0000-0000-000000000000/reader", "", 401)
	check("PUT", api+"books/00000000-0000-0000-0000-000000000000/progress", "{}", 401)
	check("GET", api+"shelf", "", 401)
	check("PUT", api+"shelf/00000000-0000-0000-0000-000000000000", "{}", 401)
	check("GET", api+"settings", "", 401)
	check("GET", api+"sources/00000000-0000-0000-0000-000000000000/pages/1", "", 401)
	check("GET", api+"libraries", "", 401)
	check("GET", api+"libraries/00000000-0000-0000-0000-000000000000/catalog", "", 401)
	check("PUT", api+"sources/00000000-0000-0000-0000-000000000000/metadata", "{}", 401)
	check("GET", api+"sources/00000000-0000-0000-0000-000000000000/parts/1", "", 401)
	check("GET", api+"directories", "", 401)
	check("GET", api+"sources/00000000-0000-0000-0000-000000000000/cover", "", 401)
	check("POST", api+"libraries", "{}", 401)
	check("POST", api+"login", "{}", 409)
	check("POST", api+"setup", "{}", 403)
	pass := rand.Text()[:6]
	check("POST", api+"setup", fmt.Sprintf(`{"username":"admin","password":"%s","key":"%s"}`, pass[:5], key), 400)
	creds := func(n int) string {
		return fmt.Sprintf(`{"username":"admin%d","password":"%s","key":"%s"}`, n, pass, key)
	}
	type result struct {
		n int
		w *httptest.ResponseRecorder
	}
	ch := make(chan result, 2)
	for n := range 2 {
		go func() { ch <- result{n, call("POST", api+"setup", creds(n), nil)} }()
	}
	winner := -1
	for range 2 {
		v := <-ch
		switch v.w.Code {
		case 204:
			winner = v.n
			cookie = v.w.Result().Cookies()[0]
		case 409:
		default:
			t.Fatalf("setup %d", v.w.Code)
		}
	}
	var count int
	if err = p.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count); err != nil || count != 1 || winner < 0 {
		t.Fatal("administrator race")
	}
	check("PUT", api+"settings/cdn", `{"enabled":true,"origin":"https://bad.example/path"}`, 400)
	check("PUT", api+"settings/cdn", `{"enabled":true,"origin":"https://static.example.com"}`, 200)
	index := check("GET", "/", "", 200).Body.String()
	if !strings.Contains(index, `integrity="sha384-`) || !strings.Contains(index, `https://static.example.com/assets/`) || strings.Contains(check("GET", "/?cdn=off", "", 200).Body.String(), "static.example.com") {
		t.Fatal("CDN integrity or bypass failed")
	}
	check("PUT", api+"settings/cdn", `{"enabled":false,"revision":1}`, 200)
	testBackground(t, check)
	// The relocation fixture needs full hashes and immediate mount retries.
	check("GET", api+"operations/scan", "", 200)
	check("PUT", api+"operations/scan", `{}`, 400)
	check("PUT", api+"operations/scan", `{"mode":"standard","workers":1,"rate":50,"batch":32,"mib":1024,"autoHash":true,"yield":true,"recover":true,"attempts":3,"wait":0,"notify":true}`, 204)
	testLibraries(t, check)
	testShelf(t, p, check)
	testReader(t, p, check)
	testPersonal(t, p, check)
	testAccess(t, p, check)
	testOIDC(t, p)
	stopWorker()
	<-workerDone
	t.Run("book_text", func(t *testing.T) { testBookText(t, p, check) })
	testTasks(t, p, check)
	testHistory(t, p, check)
	testOpenAccess(t, p, check)
	t.Run("personal_push", func(t *testing.T) { testPersonalPush(t, p, check) })
	testPT(t, p, check)
	testMetadataSearch(t, p, check)
	t.Run("ai_and_cloud", func(t *testing.T) { testServices(t, p, check) })
	diagnostics := check("GET", api+"operations", "", 200).Body.String()
	if !strings.Contains(diagnostics, `"available":true`) || strings.Contains(diagnostics, "password") {
		t.Fatal("diagnostics contract", diagnostics)
	}
	var monitoring struct {
		Database struct {
			Type, Address, Name string
			Maximum, Busy, Idle int
		}
		Cache struct {
			Type      string
			Connected bool
		}
		Queue     map[string]int
		CheckedAt string `json:"checked_at"`
	}
	if err := json.Unmarshal([]byte(diagnostics), &monitoring); err != nil {
		t.Fatal(err)
	}
	if monitoring.Database.Type != "PostgreSQL" || monitoring.Database.Maximum < 2 || monitoring.Database.Address == "" || monitoring.Database.Name == "" || monitoring.Cache.Type != "memory" || !monitoring.Cache.Connected || monitoring.CheckedAt == "" || monitoring.Queue == nil {
		t.Fatal("incomplete infrastructure monitoring contract")
	}
	check("GET", "/live", "", 200)
	check("GET", "/health", "", 200)
	check("POST", api+"setup", creds(0), 409)
	check("GET", api+"me", "", 200)
	body := `{"site_name":"云间书架","theme":"dark","show_status":false,"revision":1}`
	check("PUT", api+"settings", strings.Replace(body, "}", `,"workers":0}`, 1), 400)
	body = strings.Replace(body, "}", `,"cover_width":480,"auto_clean":false}`, 1)
	check("PUT", api+"settings", body, 200)
	var audited bool
	if err = p.QueryRow(ctx, `SELECT snapshot->>'cover_width'='480' AND snapshot->>'auto_clean'='false' FROM settings_history WHERE revision=2`).Scan(&audited); err != nil || !audited {
		t.Fatal("media audit", err)
	}
	check("PUT", api+"settings", body, 409)
	check("POST", api+"logout", "", 204)
	check("GET", api+"books/00000000-0000-0000-0000-000000000000/reader", "", 401)
	check("PUT", api+"books/00000000-0000-0000-0000-000000000000/progress", "{}", 401)
	check("GET", api+"shelf", "", 401)
	check("PUT", api+"shelf/00000000-0000-0000-0000-000000000000", "{}", 401)
	check("GET", api+"settings", "", 401)
	p.Close()
	again, err := open(ctx, u.String(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	var queued int
	if err = again.QueryRow(ctx, `SELECT count(*) FROM scan_tasks WHERE state='queued'`).Scan(&queued); err != nil || queued != 1 {
		t.Fatal("durable queue lost after reconnect", err, queued)
	}
	h = router(again, "")
	cookie = check("POST", api+"login", creds(winner), 204).Result().Cookies()[0]
	background := check("GET", api+"appearance/background", "", 200).Body.String()
	if !strings.Contains(background, `"opacity":35`) || !strings.Contains(background, `"custom":true`) {
		t.Fatal("background lost after reconnect")
	}
	got := check("GET", api+"settings", "", 200).Body.String()
	if !strings.Contains(got, "云间书架") || !strings.Contains(got, `"theme":"dark"`) || !strings.Contains(got, `"show_status":false`) {
		t.Fatal("settings lost")
	}
	var history []map[string]any
	if json.Unmarshal(check("GET", api+"history", "", 200).Body.Bytes(), &history) != nil || len(history) != 2 || history[0]["site_name"] != "云间书架" {
		t.Fatal("history mismatch")
	}
	if _, err = again.Exec(ctx, `INSERT INTO goose_db_version(version_id,is_applied) VALUES(999,true)`); err != nil {
		t.Fatal(err)
	}
	if newer, err := open(ctx, u.String(), ""); err == nil {
		newer.Close()
		t.Fatal("newer schema accepted by older application")
	}
}
