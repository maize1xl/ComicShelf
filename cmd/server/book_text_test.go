package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testBookText(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	ctx := t.Context()
	a := api{pool: p}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := filepath.Join(t.TempDir(), "samples")
	must(os.MkdirAll(filepath.Join(dir, "English"), 0700))
	cmd := exec.CommandContext(ctx, "node", "-e", `const {createCanvas}=require('@napi-rs/canvas');const c=createCanvas(720,130),x=c.getContext('2d');x.fillStyle='white';x.fillRect(0,0,720,130);x.fillStyle='black';x.font='bold 64px sans-serif';x.fillText('COMIC SHELF',32,90);process.stdout.write(c.toBuffer('image/png'))`)
	cmd.Dir = filepath.Join("..", "media")
	png, err := cmd.Output()
	must(err)
	for _, file := range []string{"1.png", "2.png"} {
		must(os.WriteFile(filepath.Join(dir, "English", file), png, 0600))
	}
	body, _ := json.Marshal(map[string]string{"name": "OCR测试", "path": dir})
	check("POST", "/api/v1/libraries", string(body), 204)
	var root, id string
	var v int64
	must(p.QueryRow(ctx, `SELECT id::text FROM library_roots WHERE root_path=$1`, dir).Scan(&root))
	check("POST", "/api/v1/libraries/"+root+"/scan", "{}", 202)
	job, err := a.claimScan(ctx)
	must(err)
	if job == nil || job.Path != dir {
		t.Fatal("unexpected job")
	}
	a.executeScan(ctx, job)
	must(p.QueryRow(ctx, `SELECT id::text,media_version FROM sources WHERE root_id=$1::uuid`, root).Scan(&id, &v))
	t.Run("signed_pages", func(t *testing.T) { testSignedPages(t, p, check, id) })
	path := "/api/v1/sources/" + id + "/text"
	req := fmt.Sprintf(`{"lang":"eng","version":%d}`, v)
	check("POST", path, req, 202)
	check("POST", path, req, 409)
	check("DELETE", path, "{}", 204)
	check("POST", path, req, 202)
	for range 2 {
		if !a.textStep(ctx) {
			t.Fatal(check("GET", path, "", 200).Body.String())
		}
	}
	if !strings.Contains(check("GET", path+"?q=comic", "", 200).Body.String(), "SHELF") {
		t.Fatal("missing OCR")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "SHELF") || strings.Contains(string(raw), dir) {
			t.Error("translation content")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"漫画书架"}}]}`)
	}))
	defer srv.Close()
	_, err = p.Exec(ctx, `UPDATE ai_settings SET endpoint=$1,model='fixture'`, srv.URL)
	must(err)
	defer p.Exec(ctx, `UPDATE ai_settings SET endpoint='',model=''`)
	check("POST", path, fmt.Sprintf(`{"lang":"eng","version":%d,"target":"简体中文","revision":1}`, v), 409)
	check("POST", path, fmt.Sprintf(`{"lang":"eng","version":%d,"target":"简体中文","revision":1,"consent":true}`, v), 202)
	for range 2 {
		if !a.textStep(ctx) {
			t.Fatal(check("GET", path, "", 200).Body.String())
		}
	}
	if !strings.Contains(check("GET", path+"?page=2", "", 200).Body.String(), "漫画书架") {
		t.Fatal("missing translation")
	}
	t.Run("external_ocr", func(t *testing.T) { testExternalOCR(t, p, check, id, v) })
}
