package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testAccess(t *testing.T, p *pgxpool.Pool, admin func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	obj := func(w *httptest.ResponseRecorder) map[string]any {
		var m map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &m))
		return m
	}
	body := func(v any) string { b, e := json.Marshal(v); must(e); return string(b) }
	var root, source, book, series, hiddenRoot, hiddenSource, hiddenBook, hiddenSeries string
	must(p.QueryRow(ctx, `SELECT s.root_id::text,s.id::text,s.book_id::text,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.relative_path='Book'`).Scan(&root, &source, &book, &series))
	must(p.QueryRow(ctx, `SELECT s.root_id::text,s.id::text,s.book_id::text,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.root_id<>$1::uuid LIMIT 1`, root).Scan(&hiddenRoot, &hiddenSource, &hiddenBook, &hiddenSeries))
	create := func(name, role string) string {
		v := obj(admin("POST", "/api/v1/users", body(map[string]any{"username": name, "password": "reader-pass", "enabled": true, "role": role, "roots": []string{root}}), 201))
		return v["id"].(string)
	}
	reader := create("access-reader", "reader")
	librarian := create("access-librarian", "librarian")
	h := router(p, "")
	token := ""
	newSession := func(user string) {
		token = rand.Text()
		_, e := p.Exec(ctx, `INSERT INTO user_sessions(digest,user_id,expires_at) VALUES($1,$2::uuid,now()+interval '1 hour')`, digest(token), user)
		must(e)
	}
	call := func(method, path, payload string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-ComicShelf", "1")
		r.AddCookie(&http.Cookie{Name: "cs_session", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("access %s %s: %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	for _, user := range []string{reader, librarian} {
		newSession(user)
		call("GET", "/operations/logs", "", 403)
		call("GET", "/operations/logs/history?download=1", "", 403)
		call("GET", "/operations/readers", "", 403)
		call("GET", "/operations/scan", "", 403)
		for _, path := range []string{"/settings/ocr", "/settings/cdn"} {
			call("GET", path, "", 403)
			call("PUT", path, `{}`, 403)
		}
		for _, path := range []string{"/ai/models", "/ai/model-test", "/sources/" + source + "/text"} {
			call("POST", path, `{}`, 403)
		}
		call("GET", "/sources/"+hiddenSource+"/text", "", 404)
		call("GET", "/sources/"+hiddenSource+"/pages/1?cs_ticket=invalid", "", 404)
	}
	newSession(reader)
	call("GET", "/appearance/background", "", 200)
	call("GET", "/appearance/background/image", "", 200)
	call("PUT", "/settings/background", `{"remove":true,"revision":5}`, 403)
	testAvatar(t, call)
	newSession(librarian)
	call("GET", "/appearance/background", "", 200)
	call("PUT", "/settings/background", `{"remove":true,"revision":5}`, 403)
	call("GET", "/account/avatar", "", 404)
	newSession(reader)
	call("GET", "/account/avatar", "", 200)
	call("GET", "/me", "", 200)
	call("GET", "/appearance", "", 200)
	var libs []map[string]any
	must(json.Unmarshal(call("GET", "/libraries", "", 200).Body.Bytes(), &libs))
	if len(libs) != 1 || libs[0]["id"] != root || libs[0]["path"] != nil {
		t.Fatal("library visibility")
	}
	shelf := obj(call("GET", "/shelf", "", 200))
	if shelf["total"] != float64(1) {
		t.Fatal("shelf filter")
	}
	for _, path := range []string{"/operations", "/cache", "/pt/settings", "/pt/feeds", "/pt/items", "/pt/downloads", "/management", "/tasks", "/tasks/events", "/schedules", "/settings", "/history", "/users", "/security/events", "/sso", "/directories", "/libraries/" + root + "/catalog"} {
		call("GET", path, "", 403)
	}
	for _, path := range []string{"/books/" + hiddenBook + "/reader", "/sources/" + hiddenSource + "/cover", "/sources/" + hiddenSource + "/pages/1", "/sources/" + hiddenSource + "/parts/1", "/sources/" + hiddenSource + "/parts/1/images/1", "/shelf/" + hiddenSeries, "/shelf/" + hiddenSeries + "/cover"} {
		call("GET", path, "", 404)
	}
	call("GET", "/books/"+book+"/reader", "", 200)
	call("PUT", "/shelf/"+series, `{}`, 403)
	call("PUT", "/sources/"+source+"/metadata", `{}`, 403)
	call("POST", "/libraries", `{}`, 403)
	call("POST", "/libraries/"+root+"/scan", `{}`, 403)
	call("PUT", "/personal/favorites/"+series, `{"favorite":true}`, 200)
	call("PUT", "/personal/favorites/"+hiddenSeries, `{"favorite":true}`, 404)
	mark := map[string]any{"book": book, "source": source, "media_version": 2, "page": 1, "offset": 0, "note": "private"}
	bookmark := obj(call("POST", "/personal/bookmarks", body(mark), 201))["id"].(string)
	mark["book"] = hiddenBook
	mark["source"] = hiddenSource
	call("POST", "/personal/bookmarks", body(mark), 404)
	list := obj(call("POST", "/personal/lists", `{"name":"private"}`, 201))["id"].(string)
	call("PUT", "/personal/lists/"+list, body(map[string]any{"name": "private", "revision": 1, "items": []string{hiddenSeries}}), 400)
	call("PUT", "/personal/lists/"+list, body(map[string]any{"name": "private", "revision": 1, "items": []string{series}}), 200)
	// Remove access: original session must stop working, new login cannot see old records.
	update := map[string]any{"role": "reader", "enabled": true, "revision": 1, "roots": []string{}}
	admin("PUT", "/api/v1/users/"+reader, body(update), 204)
	call("GET", "/me", "", 401)
	newSession(reader)
	d := obj(call("GET", "/personal", "", 200))
	if d["stats"].(map[string]any)["favorites"] != float64(0) || d["stats"].(map[string]any)["bookmarks"] != float64(0) || len(d["lists"].([]any)[0].(map[string]any)["items"].([]any)) != 0 {
		t.Fatal("revoked personal records leaked")
	}
	call("PUT", "/personal/bookmarks/"+bookmark, `{"delete":true}`, 404)
	call("PUT", "/personal/lists/"+list, `{"name":"renamed while hidden","revision":2,"items":[]}`, 200)
	var n int
	must(p.QueryRow(ctx, `SELECT count(*) FROM personal_list_items WHERE list_id=$1::uuid`, list).Scan(&n))
	if n != 1 {
		t.Fatal("hidden list items lost")
	}
	update["revision"] = 2
	update["roots"] = []string{root}
	admin("PUT", "/api/v1/users/"+reader, body(update), 204)
	newSession(reader)
	d = obj(call("GET", "/personal", "", 200))
	if d["stats"].(map[string]any)["favorites"] != float64(1) {
		t.Fatal("access restore")
	}
	newSession(librarian)
	call("GET", "/operations", "", 403)
	call("GET", "/cache", "", 403)
	call("POST", "/cache/clear", `{}`, 403)
	call("GET", "/pt/settings", "", 403)
	call("GET", "/pt/items", "", 403)
	call("GET", "/management", "", 200)
	call("GET", "/tasks", "", 200)
	call("GET", "/schedules", "", 200)
	call("PUT", "/schedules/"+hiddenRoot, `{"enabled":true,"interval_minutes":15,"revision":0}`, 404)
	var hiddenTask string
	must(p.QueryRow(ctx, `INSERT INTO scan_tasks(root_id,trigger,state) VALUES($1::uuid,'manual','failed') RETURNING id::text`, hiddenRoot).Scan(&hiddenTask))
	call("POST", "/tasks/"+hiddenTask+"/retry", `{}`, 404)
	call("POST", "/tasks/"+hiddenTask+"/cancel", `{}`, 404)
	if strings.Contains(call("GET", "/tasks", "", 200).Body.String(), hiddenTask) {
		t.Fatal("hidden task leaked")
	}
	call("GET", "/libraries/"+root+"/sources", "", 200)
	call("GET", "/directories", "", 403)
	call("GET", "/users", "", 403)
	call("GET", "/libraries/"+hiddenRoot+"/sources", "", 404)
	call("PUT", "/shelf/"+series, `{}`, 400)
	call("PUT", "/shelf/"+hiddenSeries, `{}`, 404)
	call("PUT", "/account/password", `{"current_password":"wrong","password":"changed-pass"}`, 403)
	// Ownership of session revocation.
	readerToken := rand.Text()
	var readerSession string
	must(p.QueryRow(ctx, `INSERT INTO user_sessions(digest,user_id,expires_at) VALUES($1,$2::uuid,now()+interval '1 hour') RETURNING id::text`, digest(readerToken), reader).Scan(&readerSession))
	call("POST", "/account/sessions/"+readerSession+"/revoke", `{}`, 404)
	call("PUT", "/account/password", `{"current_password":"reader-pass","password":"changed-pass"}`, 204)
	call("GET", "/me", "", 401)
	update = map[string]any{"role": "reader", "enabled": false, "revision": 3, "roots": []string{root}}
	admin("PUT", "/api/v1/users/"+reader, body(update), 204)
	newSession(reader)
	call("GET", "/me", "", 401)
	// The sole local administrator cannot be disabled or demoted.
	var owner string
	must(p.QueryRow(ctx, `SELECT owner_id::text FROM system_settings`).Scan(&owner))
	_, e := p.Exec(ctx, `UPDATE users SET is_admin=false,role='reader' WHERE id<>$1::uuid`, owner)
	must(e)
	var revision int64
	must(p.QueryRow(ctx, `SELECT revision FROM users WHERE id=$1::uuid`, owner).Scan(&revision))
	admin("PUT", "/api/v1/users/"+owner, fmt.Sprintf(`{"revision":%d,"role":"reader","enabled":true,"roots":[]}`, revision), 409)
	t.Log("PASS access: scoped shelf/media/personal data, reader/librarian restrictions, preserved hidden list items, revoke/restore, disabled users, password sessions, last-local-admin guard")
}
