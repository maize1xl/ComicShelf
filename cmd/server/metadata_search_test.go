package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSearchVariants(t *testing.T) {
	got := searchVariants("  ＡＢＣ　進擊的巨人  ")
	joined := strings.Join(got, "|")
	if !strings.Contains(joined, "abc 进击的巨人") || !strings.Contains(joined, "abc 進擊的巨人") {
		t.Fatalf("normalization: %v", got)
	}
}
func TestSiteOriginValidation(t *testing.T) {
	for _, raw := range []string{"https://example.test.evil/search", "http://example.test/search", "https://example.test:999/search"} {
		in := ptSiteInput{Name: "test", Origin: "https://example.test", SearchKind: "torznab", SearchURL: raw}
		if validatePTSite(&in) {
			t.Fatal("cross-origin endpoint accepted")
		}
	}
}
func testMetadataSearch(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	var id string
	if e := p.QueryRow(ctx, `SELECT id::text FROM shelf_series WHERE merged_into IS NULL LIMIT 1`).Scan(&id); e != nil {
		t.Fatal(e)
	}
	path := "/api/v1/shelf/" + id + "/metadata"
	check("PUT", path, `{"genres":["奇幻","奇幻"],"styles":["日常"],"rating":"adult","work_type":"故事漫画","revision":0}`, 204)
	check("PUT", path, `{"genres":[],"styles":[],"rating":"general","revision":0}`, 409)
	body := check("GET", path, "", 200).Body.String()
	if !strings.Contains(body, `"manual_confirmed":true`) || !strings.Contains(body, `"rating":"adult"`) {
		t.Fatal("manual metadata missing")
	}
	if _, e := p.Exec(ctx, `UPDATE shelf_series SET chinese_title='進擊的巨人',aliases=ARRAY['進撃の巨人'] WHERE id=$1::uuid`, id); e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{"进击的巨人", "進撃の巨人"} {
		if !strings.Contains(check("GET", "/api/v1/search?q="+url.QueryEscape(q), "", 200).Body.String(), id) {
			t.Fatal("multilingual local search missing")
		}
	}
	check("POST", "/api/v1/classification/rules", `{"name":"巨人分类测试","keywords":["巨人"],"exclude_words":[],"dimension":"genre","label":"冒险","priority":5,"enabled":true}`, 200)
	suggestion := check("POST", "/api/v1/shelf/"+id+"/classification-suggestions", `{}`, 200).Body.String()
	if !strings.Contains(suggestion, `"label":"冒险"`) || !strings.Contains(suggestion, `"applied":false`) {
		t.Fatal("rule suggestion missing")
	}
	if strings.Contains(check("GET", path, "", 200).Body.String(), "冒险") {
		t.Fatal("rule overwrote manually confirmed classification")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintf(w, `<rss><channel><item><title>[简体] Live test Fixture</title><guid>live-fixture</guid><enclosure url="http://%s/download?token=private-download" length="12345" type="application/x-bittorrent"/></item></channel></rss>`, r.Host)
	}))
	defer server.Close()
	siteJSON := fmt.Sprintf(`{"name":"搜索测试","origin":%q,"enabled":true,"search_kind":"torznab","search_url":%q}`, server.URL, server.URL+"/api?apikey=private-fixture")
	var site map[string]string
	if e := json.Unmarshal(check("POST", "/api/v1/pt/sites", siteJSON, 200).Body.Bytes(), &site); e != nil {
		t.Fatal(e)
	}
	var feedID string
	if e := p.QueryRow(ctx, `INSERT INTO pt_feeds(name,kind,url,enabled,interval_minutes,site_id) VALUES('绑定测试','rss',$1,true,60,$2::uuid) RETURNING id::text`, server.URL+"/rss", site["id"]).Scan(&feedID); e != nil {
		t.Fatal(e)
	}
	check("PUT", "/api/v1/pt/feeds/"+feedID, `{"name":"绑定测试","kind":"rss","url":"https://other.test/rss","enabled":true,"interval_minutes":60,"revision":1}`, 400)
	check("PUT", "/api/v1/pt/sites/"+site["id"], `{"name":"搜索测试","origin":"https://other.test","enabled":true,"search_kind":"none","revision":1}`, 409)
	if strings.Contains(check("GET", "/api/v1/pt/sites", "", 200).Body.String(), "private-fixture") {
		t.Fatal("search credential leaked")
	}
	if _, e := p.Exec(ctx, `UPDATE pt_settings SET enabled=false`); e != nil {
		t.Fatal(e)
	}
	check("GET", "/api/v1/search/pt?q=test", "", 200)
	if calls.Load() != 0 {
		t.Fatal("disabled PT issued network call")
	}
	if _, e := p.Exec(ctx, `UPDATE pt_settings SET enabled=true`); e != nil {
		t.Fatal(e)
	}
	check("GET", "/api/v1/search/pt?q=test", "", 200)
	if calls.Load() != 1 {
		t.Fatal("enabled search source not queried")
	}
	var liveID string
	if e := p.QueryRow(ctx, `SELECT id::text FROM pt_items WHERE site_id=$1::uuid`, site["id"]).Scan(&liveID); e != nil {
		t.Fatal(e)
	}
	// Reader and librarian sessions can discover and download, but never manage PT.
	var itemID string
	if e := p.QueryRow(ctx, `INSERT INTO pt_items(feed_id,external_key,title,download_url) VALUES($1::uuid,'permission-fixture','权限测试资源',$2) RETURNING id::text`, feedID, server.URL+"/download").Scan(&itemID); e != nil {
		t.Fatal(e)
	}
	var oldURL, oldSave string
	if e := p.QueryRow(ctx, `SELECT downloader_url,save_path FROM pt_settings`).Scan(&oldURL, &oldSave); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Exec(ctx, `UPDATE pt_settings SET downloader_url=$1,save_path='/downloads'`, server.URL); e != nil {
		t.Fatal(e)
	}
	defer p.Exec(ctx, `UPDATE pt_settings SET downloader_url=$1,save_path=$2`, oldURL, oldSave)
	h := router(p, "")
	for _, role := range []string{"reader", "librarian"} {
		secret := "pt-search-session-" + role
		var user map[string]string
		if e := json.Unmarshal(check("POST", "/api/v1/users", fmt.Sprintf(`{"username":"pt-permission-%s","password":"fixture-pass","enabled":true,"role":%q,"roots":[]}`, role, role), 201).Body.Bytes(), &user); e != nil {
			t.Fatal(e)
		}
		if _, e := p.Exec(ctx, `INSERT INTO user_sessions(digest,user_id,expires_at) VALUES($1,$2::uuid,now()+interval '1 hour')`, digest(secret), user["id"]); e != nil {
			t.Fatal(e)
		}
		call := func(method, path, body string, want int) string {
			t.Helper()
			r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-ComicShelf", "1")
			r.AddCookie(&http.Cookie{Name: "cs_session", Value: secret})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s %s: %d want %d %s", role, path, w.Code, want, w.Body.String())
			}
			return w.Body.String()
		}
		if !strings.Contains(call("GET", "/search/capabilities", "", 200), `"pt":true`) {
			t.Fatal("PT not available to signed-in user")
		}
		var edition string
		if err := p.QueryRow(ctx, `SELECT id::text FROM shelf_editions WHERE series_id=$1::uuid LIMIT 1`, id).Scan(&edition); err != nil {
			t.Fatal(err)
		}
		followPath := "/personal/follows/" + id
		followBody := fmt.Sprintf(`{"edition_id":%q,"enabled":true}`, edition)
		call("PUT", followPath, followBody, 404)
		call("PUT", "/personal/collections/"+id, "", 404)
		call("GET", followPath+"/gaps", "", 404)
		if _, err := p.Exec(ctx, `INSERT INTO user_library_access(user_id,root_id) SELECT $1::uuid,root_id FROM shelf_series WHERE id=$2::uuid`, user["id"], id); err != nil {
			t.Fatal(err)
		}
		call("PUT", followPath, followBody, 204)
		if !strings.Contains(call("GET", "/personal/follows", "", 200), edition) || strings.Contains(check("GET", "/api/v1/personal/follows", "", 200).Body.String(), edition) {
			t.Fatal("follow isolation")
		}
		if _, err := p.Exec(ctx, `DELETE FROM user_library_access WHERE user_id=$1::uuid`, user["id"]); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(call("GET", "/personal/follows", "", 200), edition) {
			t.Fatal("revoked follow visible")
		}
		result := call("GET", "/search/pt?q=test", "", 200)
		if !strings.Contains(result, liveID) || strings.Contains(result, "private-download") {
			t.Fatal("live result missing or credential leaked")
		}
		liveDownload := call("POST", "/pt/items/"+liveID+"/download", `{"confirm":true}`, 202)
		var job map[string]string
		if e := json.Unmarshal([]byte(liveDownload), &job); e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(call("GET", "/pt/downloads", "", 200), job["id"]) {
			t.Fatal("shared download missing for requester")
		}
		call("GET", "/pt/items", "", 200)
		preview := call("POST", "/pt/items/"+itemID+"/download", `{"confirm":false}`, 200)
		if strings.Contains(preview, "save_path") || strings.Contains(preview, "root_id") {
			t.Fatal("server configuration leaked in download preview")
		}
		for _, limits := range []string{`{"daily":1}`, `{"active":1}`, `{"seconds":60}`, `{"mib":1}`} {
			if _, err := p.Exec(ctx, `UPDATE pt_settings SET download_limits=$1::jsonb`, limits); err != nil {
				t.Fatal(err)
			}
			call("POST", "/pt/items/"+liveID+"/download", `{"confirm":true}`, 202)
			call("POST", "/pt/items/"+itemID+"/download", `{"confirm":false}`, 200)
			call("POST", "/pt/items/"+itemID+"/download", `{"confirm":true}`, 429)
		}
		if _, err := p.Exec(ctx, `UPDATE pt_items SET size_bytes=1048576 WHERE id=$1::uuid`, itemID); err != nil {
			t.Fatal(err)
		}
		call("POST", "/pt/items/"+itemID+"/download", `{"confirm":true}`, 429)
		if _, err := p.Exec(ctx, `UPDATE pt_settings SET download_limits='{}'`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Exec(ctx, `UPDATE pt_items SET size_bytes=0 WHERE id=$1::uuid`, itemID); err != nil {
			t.Fatal(err)
		}
		call("POST", "/pt/items/"+itemID+"/download", `{"confirm":true}`, 202)
		for _, path := range []string{"/pt/overview", "/pt/settings", "/pt/sites", "/pt/feeds", "/classification/rules", "/ai/settings", "/ai/reviews", "/pt/cookie-config"} {
			call("GET", path, "", 403)
		}
		call("POST", "/pt/sites", `{}`, 403)
		call("PUT", "/pt/settings", `{}`, 403)
	}
	check("PUT", "/api/v1/pt/feeds/"+feedID+"/rules", `{"revision":1,"rules":{"include":["test"],"languages":["zh-Hans"],"preferred_language":"zh-Hans","automatic":true}}`, 204)
	for range 2 {
		check("POST", "/api/v1/pt/feeds/"+feedID+"/refresh", `{}`, 200)
	}
	var autoCount int
	if e := p.QueryRow(ctx, `SELECT count(*) FROM pt_downloads d JOIN pt_items i ON i.id=d.item_id WHERE i.feed_id=$1::uuid AND i.title LIKE '%Live test%'`, feedID).Scan(&autoCount); e != nil {
		t.Fatal(e)
	}
	if autoCount != 1 {
		t.Fatalf("automatic subscription must submit once: %d", autoCount)
	}
	if !strings.Contains(check("POST", "/api/v1/pt/feeds/"+feedID+"/rules/preview", `{"include":["test"],"automatic":true}`, 200).Body.String(), `"automatic":true`) {
		t.Fatal("rule preview missing")
	}
	var downloadID, rootID, relative, seriesID, scanID string
	if e := p.QueryRow(ctx, `SELECT id::text FROM pt_downloads WHERE item_id=$1::uuid`, liveID).Scan(&downloadID); e != nil {
		t.Fatal(e)
	}
	if e := p.QueryRow(ctx, `SELECT s.root_id::text,s.relative_path,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE NOT s.missing LIMIT 1`).Scan(&rootID, &relative, &seriesID); e != nil {
		t.Fatal(e)
	}
	if e := p.QueryRow(ctx, `INSERT INTO scan_tasks(root_id,trigger,state) VALUES($1::uuid,'pt','succeeded') RETURNING id::text`, rootID).Scan(&scanID); e != nil {
		t.Fatal(e)
	}
	if _, e := p.Exec(ctx, `UPDATE pt_downloads SET state='imported',import_state='scanning',scan_task_id=$2::uuid,root_id=$3::uuid,content_relative=$4 WHERE id=$1::uuid`, downloadID, scanID, rootID, relative); e != nil {
		t.Fatal(e)
	}
	conn, e := p.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e := ptReconcileImport(ctx, conn, downloadID); e != nil {
			conn.Release()
			t.Fatal(e)
		}
	}
	conn.Release()
	var noticeCount int
	var indexedSeries, state string
	if e := p.QueryRow(ctx, `SELECT import_state,result_series_id::text FROM pt_downloads WHERE id=$1::uuid`, downloadID).Scan(&state, &indexedSeries); e != nil {
		t.Fatal(e)
	}
	if state != "indexed" || indexedSeries != seriesID {
		t.Fatal("import did not resolve indexed content")
	}
	if e := p.QueryRow(ctx, `SELECT count(*) FROM user_notices WHERE target_id=$1::uuid`, downloadID).Scan(&noticeCount); e != nil {
		t.Fatal(e)
	}
	check("GET", "/api/v1/pt/overview", "", 200)
	check("GET", "/api/v1/pt/downloads?import_state=indexed", "", 200)
	if noticeCount != 2 {
		t.Fatalf("requester notifications must deduplicate: %d", noticeCount)
	}
	var ownNotice, otherNotice string
	if e := p.QueryRow(ctx, `SELECT n.id::text FROM user_notices n JOIN users u ON u.id=n.user_id WHERE n.target_id=$1::uuid AND u.username='pt-permission-reader'`, downloadID).Scan(&ownNotice); e != nil {
		t.Fatal(e)
	}
	if e := p.QueryRow(ctx, `SELECT n.id::text FROM user_notices n JOIN users u ON u.id=n.user_id WHERE n.target_id=$1::uuid AND u.username='pt-permission-librarian'`, downloadID).Scan(&otherNotice); e != nil {
		t.Fatal(e)
	}
	for _, test := range []struct {
		method, path string
		status       int
	}{{"GET", "/notices", 200}, {"GET", "/notices/unread", 200}, {"PUT", "/notices/read-all", 204}, {"PUT", "/notices/read-all", 204}, {"PUT", "/notices/" + otherNotice + "/read", 404}, {"PUT", "/notices/" + ownNotice + "/read", 204}} {
		r := httptest.NewRequest(test.method, "/api/v1"+test.path, strings.NewReader(`{}`))
		r.Header.Set("X-ComicShelf", "1")
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "cs_session", Value: "pt-search-session-reader"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("notice access: %d %s", w.Code, w.Body.String())
		}
		if test.method == "GET" && strings.Contains(w.Body.String(), otherNotice) {
			t.Fatal("other user notice leaked")
		}
	}
	var ownRead, otherRead bool
	if err := p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM user_notice_reads WHERE notice_id=$1::uuid),EXISTS(SELECT FROM user_notice_reads WHERE notice_id=$2::uuid)`, ownNotice, otherNotice).Scan(&ownRead, &otherRead); err != nil || !ownRead || otherRead {
		t.Fatalf("read-all isolation: %v %v %v", ownRead, otherRead, err)
	}
	beforeDisable := calls.Load()
	if _, e := p.Exec(ctx, `UPDATE pt_sites SET enabled=false WHERE id=$1::uuid`, site["id"]); e != nil {
		t.Fatal(e)
	}
	check("GET", "/api/v1/search/pt?q=test", "", 200)
	check("POST", "/api/v1/pt/items/"+itemID+"/download", `{"confirm":true}`, 404)
	var pendingID string
	if e := p.QueryRow(ctx, `SELECT id::text FROM pt_downloads WHERE item_id=$1::uuid`, itemID).Scan(&pendingID); e != nil {
		t.Fatal(e)
	}
	check("POST", "/api/v1/pt/downloads/"+pendingID+"/sync", `{}`, 204)
	if calls.Load() != beforeDisable {
		t.Fatal("disabled site queried")
	}
	if _, e := p.Exec(ctx, `UPDATE pt_settings SET enabled=false`); e != nil {
		t.Fatal(e)
	}
}
