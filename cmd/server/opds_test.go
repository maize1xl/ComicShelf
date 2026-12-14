package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testOPDS(t *testing.T, p *pgxpool.Pool, handler http.Handler, root, book, hidden, token string, mint func([]string) (string, string)) {
	t.Helper()
	var dir, id string
	if err := p.QueryRow(t.Context(), `SELECT root_path FROM library_roots WHERE id=$1::uuid`, root).Scan(&dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "opds-fixture.cbz")
	original := []byte("original-read-only-range-fixture")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	if err := p.QueryRow(t.Context(), `INSERT INTO sources(root_id,relative_path,format,page_count,book_id) VALUES($1::uuid,'opds-fixture.cbz','ZIP',1,$2::uuid) RETURNING id::text`, root, book).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer p.Exec(t.Context(), `DELETE FROM sources WHERE id=$1::uuid`, id)
	call := func(secret, path, rng string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "http://127.0.0.1/api/v1"+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		if secret != "" {
			r.SetBasicAuth("ComicShelf", secret)
		}
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("OPDS %s: %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	call("", "/opds", "", 401)
	w := call(token, "/opds", "", 200)
	var feed opdsFeed
	if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.Body.String(), id) || strings.Contains(w.Body.String(), hidden) || strings.Contains(w.Body.String(), "/file") {
		t.Fatal("catalog scope or download scope leak")
	}
	call(token, "/opds/sources/"+id+"/file", "", 403)
	_, download := mint([]string{"library:read", "download:read"})
	w = call(download, "/opds?q=opds-fixture", "", 200)
	if !strings.Contains(w.Body.String(), id+"/file") {
		t.Fatal("missing acquisition link")
	}
	if _, err := p.Exec(t.Context(), `UPDATE nas_settings SET readers=readers||'{"download":false}'`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(call(download, "/opds?q=opds-fixture", "", 200).Body.String(), id+"/file") {
		t.Fatal("disabled download advertised")
	}
	call(download, "/opds/sources/"+id+"/file", "bytes=0-7", 403)
	if _, err := p.Exec(t.Context(), `UPDATE nas_settings SET readers=DEFAULT`); err != nil {
		t.Fatal(err)
	}
	call(download, "/opds/sources/"+hidden+"/file", "", 404)
	w = call(download, "/opds/sources/"+id+"/file", "bytes=0-7", 206)
	if w.Body.String() != string(original[:8]) {
		t.Fatal("range mismatch")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != string(original) {
		t.Fatal("source changed", err)
	}
	call(download, "/opds/search", "", 200)
}
