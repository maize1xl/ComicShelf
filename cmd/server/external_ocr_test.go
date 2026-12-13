package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testExternalOCR(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder, id string, v int64) {
	ctx := t.Context()
	a := api{pool: p}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var payload map[string][]byte
		if r.Method != "POST" || r.URL.Path != "/captcha/base64" || json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 1 || !bytes.HasPrefix(payload["base64_img"], []byte{255, 216}) {
			t.Error("bad OCR request")
		}
		fmt.Fprint(w, `{"result":"Comic2026"}`)
	}))
	defer srv.Close()
	const cfg = "/api/v1/settings/ocr"
	path := "/api/v1/sources/" + id + "/text"
	save := func(rev int, on, adult bool) {
		check("PUT", cfg, fmt.Sprintf(`{"revision":%d,"endpoint":%q,"enabled":%t,"allow_adult":%t}`, rev, srv.URL+"/captcha/base64", on, adult), 200)
	}
	submit := func(rev, status int) {
		check("POST", path, fmt.Sprintf(`{"lang":"external_alnum","version":%d,"ocr_consent":true,"ocr_revision":%d}`, v, rev), status)
	}
	rating := func(r string) {
		_, err := p.Exec(ctx, `INSERT INTO series_metadata(series_id,rating) SELECT e.series_id,$2 FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.id=$1::uuid ON CONFLICT(series_id) DO UPDATE SET rating=EXCLUDED.rating`, id, r)
		if err != nil {
			t.Fatal(err)
		}
	}
	submit(1, 403)
	save(1, true, false)
	submit(2, 403)
	rating("adult")
	submit(2, 403)
	rating("general")
	submit(2, 202)
	rating("adult")
	a.textStep(ctx)
	if calls.Load() != 0 {
		t.Fatal("page leaked after rating changed")
	}
	save(2, false, true)
	submit(3, 403)
	save(3, true, true)
	submit(3, 403)
	submit(4, 202)
	if !a.textStep(ctx) || calls.Load() != 1 {
		t.Fatal("allowed external request failed", check("GET", path, "", 200).Body.String())
	}
	save(4, true, false)
	a.textStep(ctx)
	if calls.Load() != 1 {
		t.Fatal("continued after adult permission revoked")
	}
	page := check("GET", path, "", 200).Body.String()
	if !strings.Contains(page, "Comic2026") || !strings.Contains(page, "SHELF") {
		t.Fatal("separate OCR results")
	}
	save(5, false, false)
}
