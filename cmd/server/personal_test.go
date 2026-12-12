package main

import (
	"comicshelf/internal/db"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"strings"
	"testing"
)

func testPersonal(t *testing.T, pool *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var book, source, series, epubBook, epubSource string
	must(pool.QueryRow(ctx, `SELECT b.id::text,s.id::text,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.relative_path='Book'`).Scan(&book, &source, &series))
	must(pool.QueryRow(ctx, `SELECT book_id::text,id::text FROM sources WHERE relative_path='test.epub'`).Scan(&epubBook, &epubSource))
	jsonBody := func(v any) string { b, e := json.Marshal(v); must(e); return string(b) }
	object := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var d map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &d))
		return d
	}
	base := "/api/v1/personal"
	d := object(check("GET", base, "", 200))
	if d["stats"].(map[string]any)["active_days"].(float64) != 1 {
		t.Fatal("daily history not recorded")
	}
	pref := preferences{Mode: "continuous", Direction: "ltr", Fit: "contain", Zoom: 120}
	check("PUT", base+"/preferences", jsonBody(pref), 200)
	check("PUT", base+"/preferences", jsonBody(pref), 409)
	pref.Revision = 1
	pref.Zoom = 40
	check("PUT", base+"/preferences", jsonBody(pref), 400)
	pref.Zoom = 130
	check("PUT", base+"/preferences", jsonBody(pref), 200)
	check("PUT", base+"/favorites/"+series, `{"favorite":true}`, 200)
	check("PUT", base+"/favorites/"+series, `{"favorite":true}`, 200)
	d = object(check("GET", base+"/items?kind=favorites", "", 200))
	if d["total"].(float64) != 1 {
		t.Fatal("favorites not idempotent")
	}
	d = object(check("POST", base+"/lists", `{"name":"周末阅读"}`, 201))
	list := d["id"].(string)
	update := map[string]any{"name": "周末书单", "revision": 1, "items": []string{series}}
	check("PUT", base+"/lists/"+list, jsonBody(update), 200)
	check("PUT", base+"/lists/"+list, jsonBody(update), 409)
	d = object(check("GET", base+"/items?kind=list&list="+list, "", 200))
	if d["total"].(float64) != 1 {
		t.Fatal("list missing work")
	}
	update["revision"] = 2
	update["items"] = []string{series, series}
	check("PUT", base+"/lists/"+list, jsonBody(update), 400)
	var otherSeries string
	must(pool.QueryRow(ctx, `SELECT id::text FROM shelf_series WHERE id<>$1::uuid AND merged_into IS NULL LIMIT 1`, series).Scan(&otherSeries))
	update["items"] = []string{otherSeries, series}
	check("PUT", base+"/lists/"+list, jsonBody(update), 200)
	d = object(check("GET", base+"/items?kind=list&list="+list, "", 200))
	if d["items"].([]any)[0].(map[string]any)["series_id"] != otherSeries {
		t.Fatal("list order")
	}
	mark := map[string]any{"book": book, "source": source, "media_version": 2, "page": 2, "offset": .4, "note": "重读这里"}
	d = object(check("POST", base+"/bookmarks", jsonBody(mark), 201))
	bookmark := d["id"].(string)
	d = object(check("GET", "/api/v1/books/"+book+"/reader?source="+source+"&bookmark="+bookmark, "", 200))
	p := d["progress"].(map[string]any)
	if p["page"] != float64(2) || p["offset"] != .4 || d["zoom"] != float64(130) {
		t.Fatal("bookmark or preference restore")
	}
	mark["media_version"] = 1
	check("POST", base+"/bookmarks", jsonBody(mark), 409)
	mark["media_version"] = 2
	mark["page"] = 999
	check("POST", base+"/bookmarks", jsonBody(mark), 409)
	check("PUT", base+"/bookmarks/"+bookmark, `{"note":"新备注"}`, 204)
	ep := map[string]any{"book": epubBook, "source": epubSource, "media_version": 1, "page": 1, "offset": .6, "note": "章节位置"}
	d = object(check("POST", base+"/bookmarks", jsonBody(ep), 201))
	var locator string
	must(pool.QueryRow(ctx, `SELECT locator FROM personal_bookmarks WHERE id=$1::uuid`, d["id"]).Scan(&locator))
	if locator != "chapter.xhtml" {
		t.Fatal("EPUB bookmark locator")
	}
	check("PUT", base+"/books/"+book+"/state", `{"state":"unread","revision":2}`, 200)
	check("PUT", base+"/books/"+book+"/state", `{"state":"completed","revision":2}`, 409)
	d = object(check("GET", base+"/items?kind=unread&q=Reader", "", 200))
	if d["total"].(float64) != 1 {
		t.Fatal("unread reset")
	}
	check("PUT", base+"/books/"+book+"/state", `{"state":"completed","revision":3}`, 200)
	d = object(check("GET", base+"/items?kind=completed&q=Reader", "", 200))
	if d["items"].([]any)[0].(map[string]any)["series_completed"] != float64(1) {
		t.Fatal("series progress")
	}
	for _, kind := range []string{"reading", "unread", "completed", "favorites", "history", "bookmarks"} {
		check("GET", base+"/items?kind="+kind, "", 200)
	}
	check("GET", base+"/items?kind=history&date=2026-02-31", "", 400)
	check("GET", base+"/items?kind=history&date=2000-01-01", "", 200)
	check("GET", base+"/items?page=0", "", 400)
	check("GET", base+"/items?kind=unknown", "", 400)
	var other pgtype.UUID
	must(pool.QueryRow(ctx, `SELECT id FROM users WHERE username='reader-isolation'`).Scan(&other))
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) { c.Set("admin", db.AdminRow{ID: other}); c.Set("role", "admin") })
	(api{pool: pool}).reader(g)
	second := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("other user %s: %d %s", path, w.Code, w.Body.String())
		}
		return w
	}
	d = object(second("GET", base, "", 200))
	if len(d["lists"].([]any)) != 0 || d["stats"].(map[string]any)["favorites"] != float64(0) || d["preferences"].(map[string]any)["zoom"] != float64(100) {
		t.Fatal("personal data leaked")
	}
	second("PUT", base+"/lists/"+list, `{"name":"hijack","revision":3,"items":[]}`, 404)
	second("PUT", base+"/bookmarks/"+bookmark, `{"delete":true}`, 404)
	second("GET", "/api/v1/books/"+book+"/reader?source="+source+"&bookmark="+bookmark, "", 404)
	for _, kind := range []string{"reading", "completed", "favorites", "history", "bookmarks"} {
		d = object(second("GET", base+"/items?kind="+kind, "", 200))
		if d["total"] != float64(0) {
			t.Fatal("other user items leaked: " + kind)
		}
	}
	d = object(second("GET", "/api/v1/books/"+book+"/reader", "", 200))
	if d["progress"].(map[string]any)["mode"] != "single" {
		t.Fatal("preferences leaked")
	}
	second("PUT", base+"/preferences", `{"mode":"double","direction":"ltr","fit":"width","zoom":150,"revision":0}`, 200)
	d = object(second("GET", "/api/v1/books/"+book+"/reader", "", 200))
	if d["progress"].(map[string]any)["mode"] != "double" || d["zoom"] != float64(150) {
		t.Fatal("new book defaults ignored")
	}
	check("PUT", base+"/bookmarks/"+bookmark, `{"delete":true}`, 204)
	check("PUT", base+"/favorites/"+series, `{"favorite":false}`, 200)
	check("PUT", base+"/lists/"+list, fmt.Sprintf(`{"revision":3,"delete":true}`), 200)
	var n int
	must(pool.QueryRow(ctx, `SELECT count(*) FROM personal_list_items WHERE list_id=$1::uuid`, list).Scan(&n))
	if n != 0 {
		t.Fatal("list items not removed")
	}
	deletePayload := func(kind string, records []any) string {
		selected := []map[string]any{}
		for _, record := range records {
			x := record.(map[string]any)
			selected = append(selected, map[string]any{"book_id": x["book_id"], "revision": x["revision"], "day": x["day"], "last_read_at": x["last_read_at"]})
		}
		return jsonBody(map[string]any{"kind": kind, "items": selected})
	}
	check("POST", base+"/records/delete", `{"kind":"reading","items":[]}`, 400)
	for _, kind := range []string{"completed", "reading", "history"} {
		records := object(check("GET", base+"/items?kind="+kind, "", 200))["items"].([]any)
		if len(records) == 0 {
			t.Fatalf("missing deletion fixture: %s", kind)
		}
		payload := deletePayload(kind, records)
		second("POST", base+"/records/delete", payload, 409)
		// A valid record followed by an invalid one must roll back the first deletion.
		invalid := map[string]any{"book_id": "00000000-0000-0000-0000-000000000000", "revision": float64(1), "day": "2000-01-01", "last_read_at": "2000-01-01T00:00:00Z"}
		check("POST", base+"/records/delete", deletePayload(kind, []any{records[0], invalid}), 409)
		check("POST", base+"/records/delete", deletePayload(kind, []any{records[0], records[0]}), 400)
		check("POST", base+"/records/delete", payload, 200)
		check("POST", base+"/records/delete", payload, 409)
		if object(check("GET", base+"/items?kind="+kind, "", 200))["total"] != float64(0) {
			t.Fatalf("records remain: %s", kind)
		}
	}
	t.Log("PASS personal deletion: progress/history, cross-user isolation, atomic rollback, duplicate and stale rejection")
	t.Log("PASS personal: preferences CAS, favorite idempotence, list order/CAS, bookmark/EPUB restore, state CAS, daily history, filters and cross-user isolation")
}
