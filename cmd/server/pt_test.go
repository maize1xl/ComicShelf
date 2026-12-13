package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func testPTToken(t *testing.T, p *pgxpool.Pool, root string) func() {
	ctx := context.Background()
	secret := "cs_pt_test_token"
	var id string
	if e := p.QueryRow(ctx, `INSERT INTO api_tokens(user_id,name,digest,prefix,scopes,expires_at) SELECT id,'pt-test',$1,'cs_pt_test',ARRAY['tasks:read'],now()+interval '1 hour' FROM users WHERE is_admin AND enabled LIMIT 1 RETURNING id::text`, digest(secret)).Scan(&id); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Exec(ctx, `INSERT INTO api_token_roots(token_id,root_id) VALUES($1::uuid,$2::uuid)`, id, root); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Exec(ctx, `UPDATE integration_settings SET api_enabled=true,mcp_enabled=true`); e != nil {
		t.Fatal(e)
	}
	h := router(p, "")
	call := func(path, method, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("PT token %s status=%d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const tools = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	if !strings.Contains(call("/mcp", "POST", tools, 200), "list_pt_items") {
		t.Fatal("PT MCP missing")
	}
	if !strings.Contains(call("/api/v1/pt/items", "GET", "", 200), "PT Fixture Comic") {
		t.Fatal("PT scoped item missing")
	}
	call("/api/v1/pt/settings", "GET", "", 403)
	call("/api/v1/personal/follows", "GET", "", 403)
	call("/api/v1/notices/channels", "GET", "", 403)
	if _, e := p.Exec(ctx, `DELETE FROM api_token_roots WHERE token_id=$1::uuid`, id); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(call("/api/v1/pt/items", "GET", "", 200), "PT Fixture Comic") {
		t.Fatal("PT token root leak")
	}
	return func() {
		call("/api/v1/pt/items", "GET", "", 403)
		if strings.Contains(call("/mcp", "POST", tools, 200), "list_pt_items") {
			t.Fatal("PT MCP exposed after disable")
		}
		_, e := p.Exec(ctx, `DELETE FROM api_tokens WHERE id=$1::uuid`, id)
		if e != nil {
			t.Fatal(e)
		}
		_, e = p.Exec(ctx, `UPDATE integration_settings SET api_enabled=false,mcp_enabled=false`)
		if e != nil {
			t.Fatal(e)
		}
	}
}
func testPTMultiSite(t *testing.T, p *pgxpool.Pool, first, firstURL string, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	var secondCalls atomic.Int32
	var other *httptest.Server
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondCalls.Add(1)
		fmt.Fprintf(w, `<rss><channel><item><title>Second Site Comic</title><guid>stable-one</guid><enclosure url="%s/download?passkey=second-secret"/></item></channel></rss>`, other.URL)
	}))
	defer other.Close()
	var made map[string]string
	body := fmt.Sprintf(`{"name":"second-site","kind":"rss","url":%q,"enabled":false,"interval_minutes":30}`, other.URL+"/rss")
	if e := json.Unmarshal(check("POST", "/api/v1/pt/feeds", body, 200).Body.Bytes(), &made); e != nil {
		t.Fatal(e)
	}
	second := made["id"]
	ctx := context.Background()
	if _, e := p.Exec(ctx, `UPDATE pt_feeds SET url=$2 WHERE id=$1::uuid`, first, firstURL+"/broken"); e != nil {
		t.Fatal(e)
	}
	check("POST", "/api/v1/pt/feeds/"+first+"/refresh", "{}", 502)
	check("POST", "/api/v1/pt/feeds/"+second+"/refresh", "{}", 200)
	var count int
	if e := p.QueryRow(ctx, `SELECT count(*) FROM pt_items WHERE feed_id=ANY($1::uuid[])`, []string{first, second}).Scan(&count); e != nil || count != 2 {
		t.Fatalf("cross-site GUID collision: %d %v", count, e)
	}
	var errorsCount int
	if e := p.QueryRow(ctx, `SELECT count(*) FROM pt_feeds WHERE id=ANY($1::uuid[]) AND last_error<>''`, []string{first, second}).Scan(&errorsCount); e != nil || errorsCount != 1 {
		t.Fatal("site errors not isolated")
	}
	if _, e := p.Exec(ctx, `UPDATE pt_feeds SET enabled=(id=$1::uuid),next_run_at=now()-interval '1 minute' WHERE id=ANY($2::uuid[])`, second, []string{first, second}); e != nil {
		t.Fatal(e)
	}
	before := secondCalls.Load()
	(api{pool: p}).ptTick(ctx)
	if secondCalls.Load() != before+1 {
		t.Fatal("second site independent schedule")
	}
	if _, e := p.Exec(ctx, `UPDATE pt_feeds SET enabled=false WHERE id=$1::uuid`, second); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Exec(ctx, `UPDATE pt_feeds SET url=$2,enabled=true,next_run_at=now()+interval '1 hour' WHERE id=$1::uuid`, first, firstURL+"/rss"); e != nil {
		t.Fatal(e)
	}
}
func TestPTTorznab(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("t") != "search" || q.Get("q") != "Comic" || q.Get("apikey") != "fixture" || q.Get("limit") != "100" {
			t.Error("Torznab query contract")
		}
		fmt.Fprintf(w, `<rss xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><item><title>Comic One</title><guid>one</guid><enclosure url="%s/dl"/><torznab:attr name="size" value="456"/></item></channel></rss>`, server.URL)
	}))
	defer server.Close()
	items, e := ptFetch(context.Background(), server.URL+"/api?apikey=fixture", "torznab", "Comic")
	if e != nil || len(items) != 1 || items[0].Size != 456 {
		t.Fatalf("Torznab parse: %#v %v", items, e)
	}
}
func TestPTFeedSafety(t *testing.T) {
	base, _ := url.Parse("https://example.test/rss?passkey=secret")
	xml := `<rss><channel><item><title>Comic A</title><guid>a</guid><enclosure url="/download?id=1" length="123"/></item><item><title>Comic A</title><guid>a</guid><link>/download?id=1</link></item><item><title>wrong origin</title><link>http://169.254.169.254/secret</link></item></channel></rss>`
	v, e := ptParseFeed([]byte(xml), base, "comic")
	if e != nil || len(v) != 1 || v[0].Size != 123 {
		t.Fatalf("parse: %v %#v", e, v)
	}
	if _, e = ptURL("http://169.254.169.254/"); e == nil {
		t.Fatal("metadata accepted")
	}
	if _, e = ptURL("https://user:password@example.test/"); e == nil {
		t.Fatal("embedded credentials accepted")
	}
	if _, e = ptParseFeed([]byte(`<html>login</html>`), base, ""); e == nil {
		t.Fatal("login accepted")
	}
	outside := t.TempDir()
	root := t.TempDir()
	if ptWithin(root, outside) {
		t.Fatal("outside root accepted")
	}
	if e := os.WriteFile(filepath.Join(root, "book.cbz"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if !ptMappedWithin(root, "/downloads/comics", "/downloads/comics/book.cbz") || ptMappedWithin(root, "/downloads/comics", "/downloads/comics/../book.cbz") || ptMappedWithin(root, "/downloads/comics", "/downloads/comics-other/book.cbz") {
		t.Fatal("path mapping boundary")
	}
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer from.Close()
	if _, e := ptHTTP(context.Background(), ptClient(), "GET", from.URL, nil); e == nil || redirected.Load() != 0 {
		t.Fatal("redirect followed")
	}
}
func testPT(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	a := api{pool: p}
	var calls, adds atomic.Int32
	tag := ""
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture.cbz")
	if e := os.WriteFile(file, []byte("mock"), 0600); e != nil {
		t.Fatal(e)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/rss":
			fmt.Fprintf(w, `<rss><channel><item><title>PT Fixture Comic 第十二卷 [简体]</title><guid>stable-one</guid><enclosure url="%s/download?passkey=secret" length="123"/></item></channel></rss>`, server.URL)
		case "/api/v2/auth/login":
			r.ParseForm()
			if r.Form.Get("username") != "fixture" || r.Form.Get("password") != "secret" {
				w.WriteHeader(403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "fixture", Path: "/"})
			fmt.Fprint(w, "Ok.")
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.0")
		case "/api/v2/torrents/add":
			if _, e := r.Cookie("SID"); e != nil {
				w.WriteHeader(403)
				return
			}
			r.ParseForm()
			tag = r.Form.Get("tags")
			if r.Form.Get("savepath") != dir {
				t.Error("wrong save path")
			}
			adds.Add(1)
			fmt.Fprint(w, "Ok.")
		case "/api/v2/torrents/info":
			json.NewEncoder(w).Encode([]ptTorrent{{Hash: "fixturehash", Progress: 1, State: "uploading", ContentPath: file, Tags: tag}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var lib, root string
	must(p.QueryRow(ctx, `INSERT INTO libraries(name) VALUES('pt-fixture') RETURNING id::text`).Scan(&lib))
	must(p.QueryRow(ctx, `INSERT INTO library_roots(library_id,root_path) VALUES($1::uuid,$2) RETURNING id::text`, lib, dir).Scan(&root))
	defer func() {
		_, e := p.Exec(ctx, `DELETE FROM pt_downloads; DELETE FROM pt_items; DELETE FROM pt_feeds; UPDATE pt_settings SET enabled=false,downloader_url='',username='',password='',save_path=''`)
		must(e)
		_, e = p.Exec(ctx, `DELETE FROM scan_tasks WHERE root_id=$1::uuid`, root)
		must(e)
		_, e = p.Exec(ctx, `DELETE FROM scan_schedules WHERE root_id=$1::uuid`, root)
		must(e)
		_, e = p.Exec(ctx, `DELETE FROM library_roots WHERE id=$1::uuid`, root)
		must(e)
		_, e = p.Exec(ctx, `DELETE FROM libraries WHERE id=$1::uuid`, lib)
		must(e)
	}()
	check("GET", "/api/v1/pt/items", "", 403)
	check("POST", "/api/v1/pt/test", "{}", 403)
	a.ptTick(ctx)
	if calls.Load() != 0 {
		t.Fatal("disabled module made request")
	}
	var cfg ptConfig
	must(json.Unmarshal(check("GET", "/api/v1/pt/settings", "", 200).Body.Bytes(), &cfg))
	body := fmt.Sprintf(`{"enabled":true,"downloader_url":%q,"username":"fixture","password":"secret","save_path":%q,"revision":%d}`, server.URL, dir, cfg.Revision)
	check("PUT", "/api/v1/pt/settings", strings.Replace(body, "{", `{"download_limits":{"daily":-1},`, 1), 400)
	check("PUT", "/api/v1/pt/settings", strings.Replace(body, "{", `{"download_limits":{"daily":10},`, 1), 204)
	if !strings.Contains(check("GET", "/api/v1/pt/settings", "", 200).Body.String(), `"daily":10`) {
		t.Fatal("download limits missing")
	}
	check("PUT", "/api/v1/pt/settings", body, 409)
	check("POST", "/api/v1/pt/test", "{}", 200)
	body = fmt.Sprintf(`{"name":"test","kind":"rss","url":%q,"keyword":"Comic","enabled":true,"interval_minutes":15,"root_id":%q}`, server.URL+"/rss?passkey=secret", root)
	var created map[string]string
	must(json.Unmarshal(check("POST", "/api/v1/pt/feeds", body, 200).Body.Bytes(), &created))
	feed := created["id"]
	var series, edition string
	must(p.QueryRow(ctx, `INSERT INTO shelf_series(root_id,match_key,title,aliases) VALUES($1::uuid,'follow','追更测试',ARRAY['PT Fixture Comic']) RETURNING id::text`, root).Scan(&series))
	must(p.QueryRow(ctx, `INSERT INTO shelf_editions(series_id,language) VALUES($1::uuid,'zh-Hans') RETURNING id::text`, series).Scan(&edition))
	defer func() {
		_, err := p.Exec(ctx, `DELETE FROM shelf_editions WHERE id=$1::uuid`, edition)
		must(err)
		_, err = p.Exec(ctx, `DELETE FROM shelf_series WHERE id=$1::uuid`, series)
		must(err)
	}()
	followPath := "/api/v1/personal/follows/" + series
	followBody := fmt.Sprintf(`{"edition_id":%q,"enabled":true}`, edition)
	check("PUT", followPath, followBody, 204)
	check("POST", "/api/v1/pt/feeds/"+feed+"/refresh", "{}", 200)
	check("POST", "/api/v1/pt/feeds/"+feed+"/refresh", "{}", 200)
	for _, path := range []string{"settings", "feeds", "items"} {
		w := check("GET", "/api/v1/pt/"+path, "", 200)
		if path == "feeds" {
			var rows []map[string]any
			if json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) == 0 {
				t.Fatal("feed list invalid")
			}
			if id, ok := rows[0]["id"].(string); !ok || !validUUID(id) {
				t.Fatal("feed UUID must be a JSON string")
			}
		}
		if path == "items" {
			var v struct{ Items []map[string]any }
			if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Items) == 0 {
				t.Fatal("item list invalid")
			}
			if id, ok := v.Items[0]["id"].(string); !ok || !validUUID(id) {
				t.Fatal("item UUID must be a JSON string")
			}
		}
		if strings.Contains(w.Body.String(), "secret") {
			t.Fatal("secret exposed in " + path)
		}
	}
	testPTMultiSite(t, p, feed, server.URL, check)
	var item string
	must(p.QueryRow(ctx, `SELECT id::text FROM pt_items WHERE feed_id=$1::uuid`, feed).Scan(&item))
	var count int
	must(p.QueryRow(ctx, `SELECT count(*) FROM pt_items WHERE feed_id=$1::uuid`, feed).Scan(&count))
	if count != 1 {
		t.Fatal("feed duplicates")
	}
	var followed []struct {
		Matches []struct {
			ID, Number, Title string
			Requested         bool
		}
	}
	listFollows := func() {
		must(json.Unmarshal(check("GET", "/api/v1/personal/follows?series="+series, "", 200).Body.Bytes(), &followed))
	}
	listFollows()
	if len(followed) != 1 || len(followed[0].Matches) != 1 || followed[0].Matches[0].Number != "12" {
		t.Fatalf("unexpected matches %+v", followed)
	}
	must(p.QueryRow(ctx, `SELECT count(*) FROM user_notices WHERE kind='follow' AND target_id=$1::uuid`, item).Scan(&count))
	if count != 1 {
		t.Fatal("duplicate or missing notice")
	}
	preview := fmt.Sprintf(`{"follow":%q,"expected_title":%q,"confirm":false}`, series, followed[0].Matches[0].Title)
	testGapFlow(t, p, check, series, edition, root, item, preview)
	check("PUT", followPath, strings.Replace(followBody, "true", "false", 1), 204)
	check("POST", "/api/v1/pt/items/"+item+"/download", preview, 409)
	check("PUT", followPath, followBody, 204)
	check("POST", "/api/v1/pt/items/"+item+"/download", preview, 200)
	must(p.QueryRow(ctx, `SELECT count(*) FROM pt_downloads`).Scan(&count))
	if count != 0 {
		t.Fatal("preview wrote download")
	}
	var job map[string]string
	must(json.Unmarshal(check("POST", "/api/v1/pt/items/"+item+"/download", strings.Replace(preview, "false", "true", 1), 202).Body.Bytes(), &job))
	listFollows()
	if !followed[0].Matches[0].Requested {
		t.Fatal("request not linked")
	}
	check("DELETE", followPath, "", 204)
	listFollows()
	if len(followed) != 0 {
		t.Fatal("cancelled follow visible")
	}
	check("POST", "/api/v1/pt/items/"+item+"/download", `{"confirm":true}`, 202)
	check("POST", "/api/v1/pt/downloads/"+job["id"]+"/sync", "{}", 204)
	check("POST", "/api/v1/pt/downloads/"+job["id"]+"/sync", "{}", 204)
	var listed struct{ Items []map[string]any }
	if json.Unmarshal(check("GET", "/api/v1/pt/downloads", "", 200).Body.Bytes(), &listed) != nil || len(listed.Items) != 1 {
		t.Fatal("download list invalid")
	}
	if id, ok := listed.Items[0]["id"].(string); !ok || id != job["id"] {
		t.Fatal("download UUID must be a JSON string")
	}
	if adds.Load() != 1 {
		t.Fatal("duplicate download submission")
	}
	var state, task string
	must(p.QueryRow(ctx, `SELECT state,scan_task_id::text FROM pt_downloads WHERE id=$1::uuid`, job["id"]).Scan(&state, &task))
	if state != "imported" || task == "" {
		t.Fatal("completion did not enqueue read-only scan")
	}
	check("POST", "/api/v1/pt/downloads/"+job["id"]+"/sync", "{}", 204)
	if adds.Load() != 1 {
		t.Fatal("imported job replayed")
	}
	// A process interruption after sending is reconciled by tag, never resent.
	_, e := p.Exec(ctx, `UPDATE pt_downloads SET state='uncertain',scan_task_id=NULL WHERE id=$1::uuid`, job["id"])
	must(e)
	check("POST", "/api/v1/pt/downloads/"+job["id"]+"/sync", "{}", 204)
	if adds.Load() != 1 {
		t.Fatal("uncertain job resent")
	}
	must(json.Unmarshal(check("GET", "/api/v1/pt/settings", "", 200).Body.Bytes(), &cfg))
	verifyDisabled := testPTToken(t, p, root)
	body = fmt.Sprintf(`{"enabled":false,"downloader_url":%q,"username":"fixture","save_path":%q,"revision":%d}`, server.URL, dir, cfg.Revision)
	check("PUT", "/api/v1/pt/settings", body, 204)
	verifyDisabled()
	before := calls.Load()
	check("POST", "/api/v1/pt/feeds/"+feed+"/refresh", "{}", 403)
	check("POST", "/api/v1/pt/downloads/"+job["id"]+"/sync", "{}", 403)
	a.ptTick(ctx)
	if calls.Load() != before {
		t.Fatal("request after disabled")
	}
	var password string
	must(p.QueryRow(ctx, `SELECT password FROM pt_settings`).Scan(&password))
	if password != "secret" {
		t.Fatal("blank update lost secret")
	}
}
