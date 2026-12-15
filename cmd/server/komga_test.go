package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKomga(t *testing.T, p *pgxpool.Pool, root, book, source, dir string, original []byte) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pass := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	must(err)
	var user, series string
	must(p.QueryRow(ctx, `INSERT INTO users(username,password_hash,role,is_admin) VALUES('komga-reader',$1,'reader',false) RETURNING id::text`, string(hash)).Scan(&user))
	must(p.QueryRow(ctx, `SELECT e.series_id::text FROM shelf_books b JOIN shelf_editions e ON e.id=b.edition_id WHERE b.id=$1::uuid`, book).Scan(&series))
	exec := func(sql string, values ...any) { t.Helper(); _, err := p.Exec(ctx, sql, values...); must(err) }
	exec(`INSERT INTO user_library_access(user_id,root_id) VALUES($1::uuid,$2::uuid)`, user, root)
	web := rand.Text()
	exec(`INSERT INTO user_sessions(digest,user_id,expires_at) VALUES($1,$2::uuid,now()+interval '1 hour')`, digest(web), user)
	handler := router(p, "")
	var token string
	call := func(method, path, body, auth string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		switch auth {
		case "":
		case "web":
			r.AddCookie(&http.Cookie{Name: "cs_session", Value: web})
			r.Header.Set("X-ComicShelf", "1")
		case "token":
			r.Header.Set("X-Auth-Token", token)
		case "cookie":
			r.AddCookie(&http.Cookie{Name: "KOMGA-SESSION", Value: token})
		default:
			r.SetBasicAuth("komga-reader", auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s expected %d got %d %.250s", method, path, code, w.Code, w.Body.String())
		}
		return w
	}
	const me = "/komga/api/v2/users/me"
	const v = "/komga/api/v1/"
	b := v + "books/" + book
	s := v + "series/" + series
	prog := b + "/read-progress"
	settings := v + "client-settings/user"
	const nonce = "0123456789abcdef0123456789abcdef"
	const marker = "koharia.connection.verify.n" + nonce
	payload := `{"` + marker + `":{"value":"` + nonce + `"}}`
	call("GET", settings+"/list", "", "", 401)
	call("PATCH", settings, payload, "", 401)
	call("DELETE", settings, `["`+marker+`"]`, "", 401)
	if call("GET", settings+"/list", "", pass, 200).Body.String() != "{}" {
		t.Fatal("expected empty settings")
	}
	call("PATCH", settings, `{"webui.libraries":{"value":"bad"}}`, pass, 400)
	call("PATCH", settings, payload, pass, 204)
	if call("GET", settings+"/list", "", pass, 200).Body.String() != payload {
		t.Fatal("Koharia verification failed")
	}
	call("DELETE", settings, `["`+marker+`"]`, pass, 204)
	if call("GET", settings+"/list", "", pass, 200).Body.String() != "{}" {
		t.Fatal("Koharia cleanup failed")
	}
	for _, path := range []string{"libraries?size=1", "genres", "publishers", "authors", "tags"} {
		var items []json.RawMessage
		must(json.Unmarshal(call("GET", v+path, "", pass, 200).Body.Bytes(), &items))
		if items == nil {
			t.Fatal(path)
		}
	}
	if !strings.Contains(call("GET", v+"collections?unpaged=true", "", pass, 200).Body.String(), `"content":[]`) {
		t.Fatal("collections wrapper")
	}
	if call("GET", me, "", "", 401).Header().Get("WWW-Authenticate") == "" {
		t.Fatal("missing challenge")
	}
	for _, path := range []string{"/komga", "/komga/", "/komga/actuator/info", "/komga/actuator/health", me, v + "libraries", b + "/pages/1"} {
		call("HEAD", path, "", "", 401)
		if call("HEAD", path, "", pass, 200).Header().Get("Set-Cookie") != "" {
			t.Fatal("probe created a session")
		}
		call("GET", path, "", pass, 200)
	}
	call("POST", v+"login/set-cookie", "", "", 401)
	token = call("POST", v+"login/set-cookie", "", pass, 204).Header().Get("X-Auth-Token")
	call("GET", me, "", "cookie", 200)
	call("GET", me, "", "bad-pass", 401)
	call("GET", me, "", "web", 401)
	token = call("GET", v+"login/set-cookie", "", pass, 204).Header().Get("X-Auth-Token")
	call("POST", "/komga/api/logout", "", "cookie", 204)
	call("GET", me, "", "token", 401)
	token = call("GET", me, "", pass, 200).Header().Get("X-Auth-Token")
	if token == "" {
		t.Fatal("no session")
	}
	get := func(path string) string { t.Helper(); return call("GET", path, "", "token", 200).Body.String() }
	libs := call("GET", v+"libraries", "", "cookie", 200).Body.String()
	if !strings.Contains(libs, root) || strings.Count(libs, `"id"`) != 1 || !strings.Contains(libs, `"root":""`) {
		t.Fatal(libs)
	}
	get(v + "libraries/" + root)
	get(s)
	get(s + "/thumbnail")
	get(b + "/thumbnail")
	get(b + "/pages/1")
	if call("GET", b+"/pages/1?convert=jpeg", "", "token", 200).Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("JPEG conversion")
	}
	exec(`UPDATE reader_devices SET generation=generation+1 WHERE user_id=$1::uuid`, user)
	call("GET", me, "", "token", 401)
	token = call("GET", me, "", pass, 200).Header().Get("X-Auth-Token")
	exec(`UPDATE reader_devices SET blocked=true WHERE user_id=$1::uuid`, user)
	call("GET", me, "", pass, 403)
	exec(`UPDATE reader_devices SET blocked=false WHERE user_id=$1::uuid`, user)
	exec(`UPDATE users SET reader_access=false WHERE id=$1::uuid`, user)
	call("GET", opdsJSON, "", pass, 403)
	call("GET", me, "", "token", 403)
	exec(`UPDATE users SET reader_access=true WHERE id=$1::uuid`, user)
	exec(`UPDATE nas_settings SET readers=readers||'{"atom":false}'`)
	call("GET", opdsAtom, "", pass, 403)
	call("GET", opdsJSON, "", pass, 200)
	exec(`UPDATE nas_settings SET readers=readers||'{"atom":true,"json":false,"komga":false}'`)
	call("HEAD", "/komga", "", pass, 403)
	call("GET", "/komga/", "", pass, 403)
	call("HEAD", opdsJSON, "", pass, 403)
	atom := call("GET", opdsAtom+"?series="+series, "", pass, 200).Body.String()
	if strings.Contains(atom, "/manifest") || !strings.Contains(atom, "{pageNumber}") {
		t.Fatal("bad Atom-only links", atom)
	}
	call("GET", "/opds/books/"+book+"/manifest", "", pass, 403)
	call("GET", "/opds/books/"+book+"/pages/0", "", pass, 200)
	exec(`UPDATE nas_settings SET readers=DEFAULT`)
	get(b + "/pages/0?zero_based=true")
	get(b + "/pages/2")
	call("GET", b+"/pages/3", "", pass, 404)
	if strings.Count(get(b+"/pages"), `"fileName"`) != 2 || !strings.Contains(get(s+"/books?unpaged=true"), book) || !strings.Contains(get(v+"series?size=1&search=Reader"), series) {
		t.Fatal("missing catalog results")
	}
	list := call("POST", v+"series/list?size=1", `{"condition":{"allOf":[{"libraryId":{"operator":"is","value":"`+root+`"}},{"deleted":{"operator":"isFalse"}}]},"fullTextSearch":"Reader"}`, pass, 200).Body.String()
	if !strings.Contains(list, series) || !strings.Contains(list, `"totalElements":1`) {
		t.Fatal(list)
	}
	if !strings.Contains(call("POST", v+"books/list", `{"condition":{"seriesId":{"is":"`+series+`"}}}`, pass, 200).Body.String(), book) {
		t.Fatal("book list")
	}
	if !strings.Contains(get(v+"series?page=1&size=1&library_id="+root), `"totalElements":1`) {
		t.Fatal("wrong total on empty page")
	}
	exec(`UPDATE shelf_series SET chinese_title='阅读测试' WHERE id=$1::uuid`, series)
	for _, term := range []string{"阅读测试", "Reader"} {
		if !strings.Contains(get(v+"series?search="+term), series) {
			t.Fatal("title search", term)
		}
	}
	exec(`UPDATE shelf_series SET chinese_title='' WHERE id=$1::uuid`, series)
	call("PATCH", prog, `{"page":3}`, pass, 400)
	call("PATCH", prog, `{"page":1}`, pass, 204)
	if !strings.Contains(get(v+"books/ondeck"), book) {
		t.Fatal("missing in progress")
	}
	native := "/api/v1/books/" + book
	var manifest struct{ Progress progress }
	must(json.Unmarshal(call("GET", native+"/reader", "", "web", 200).Body.Bytes(), &manifest))
	if manifest.Progress.Page != 1 || manifest.Progress.Source != source || manifest.Progress.Revision != 1 {
		t.Fatal(manifest)
	}
	manifest.Progress.Page = 2
	manifest.Progress.Completed = true
	body, err := json.Marshal(manifest.Progress)
	must(err)
	call("PUT", native+"/progress", string(body), "web", 200)
	if !strings.Contains(get(b), `"completed":true`) || !strings.Contains(get(s), `"booksReadCount":1`) {
		t.Fatal("web progress missing")
	}
	call("DELETE", prog, "", pass, 204)
	if strings.Contains(get(b), `"readProgress"`) {
		t.Fatal("not reset")
	}
	call("PATCH", prog, `{"completed":true}`, pass, 204)
	if !strings.Contains(get(b), `"page":2`) {
		t.Fatal("completion not on final page")
	}
	call("DELETE", prog, "", pass, 204)
	call("GET", "/api/v1/opds/sources/"+source+"/file", "", pass, 403)
	testOPDSReader(t, call, pass, root, series, book, b)
	exec(`DELETE FROM user_library_access WHERE user_id=$1::uuid`, user)
	for _, suffix := range []string{"/manifest", "/cover", "/pages/0", "/progression"} {
		call("GET", "/opds/books/"+book+suffix, "", pass, 404)
		call("HEAD", "/opds/books/"+book+suffix, "", pass, 404)
	}
	call("PUT", "/opds/books/"+book+"/progression", "{}", pass, 404)
	call("GET", opdsJSON+"?series="+series, "", pass, 404)
	for _, path := range []string{s, s + "/books", s + "/thumbnail", b, b + "/pages", b + "/pages/1", v + "libraries/" + root} {
		call("GET", path, "", "token", 404)
	}
	call("DELETE", prog, "", pass, 404)
	call("PATCH", prog, `{"page":1}`, pass, 404)
	exec(`UPDATE users SET enabled=false WHERE id=$1::uuid`, user)
	call("GET", me, "", "token", 401)
	call("GET", me, "", pass, 401)
	exec(`UPDATE users SET enabled=true,password_hash='!' WHERE id=$1::uuid`, user)
	call("GET", opdsAtom, "", pass, 401)
	call("GET", me, "", "cookie", 401)
	call("GET", me, "", pass, 401)
	data, err := os.ReadFile(filepath.Join(dir, "Book", "1.png"))
	must(err)
	if !bytes.Equal(original, data) {
		t.Fatal("source changed")
	}
	exec(`DELETE FROM users WHERE id=$1::uuid`, user)
}
