package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testMissingSources(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	ctx := t.Context()
	a := api{pool: p}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	rootPath := filepath.Join(dir, "books")
	for _, name := range []string{"SyncFixture", "KeepFixture"} {
		folder := filepath.Join(rootPath, name)
		must(os.MkdirAll(folder, 0700))
		for _, file := range []string{"1.jpg", "2.jpg"} {
			must(os.WriteFile(filepath.Join(folder, file), []byte(name+file), 0600))
		}
	}
	data, _ := json.Marshal(map[string]string{"name": "同步验收", "path": rootPath})
	check("POST", "/api/v1/libraries", string(data), 204)
	var root string
	must(p.QueryRow(ctx, `SELECT id::text FROM library_roots WHERE root_path=$1`, rootPath).Scan(&root))
	scan := func(query, want string) string {
		t.Helper()
		check("POST", "/api/v1/libraries/"+root+"/scan"+query, "{}", 202)
		j, err := a.claimScan(ctx)
		must(err)
		if j == nil || j.Path != rootPath {
			t.Fatal("unexpected scan")
		}
		var logs bytes.Buffer
		previous := slog.Default()
		defer slog.SetDefault(previous)
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		// Exercise the terminal offline result with automatic recovery disabled.
		j.Options.Recover = false
		a.executeScan(ctx, j)
		encoded, _ := json.Marshal(rootPath)
		if strings.Contains(logs.String(), j.Token) || strings.Contains(logs.String(), "SyncFixture") || strings.Contains(logs.String(), "1.jpg") || bytes.Contains(logs.Bytes(), encoded[1:len(encoded)-1]) {
			t.Fatal("private scan data in logs")
		}
		if want == "empty" && (!strings.Contains(logs.String(), "资源库扫描失败") || !strings.Contains(logs.String(), "未发现支持的漫画文件")) {
			t.Fatal("missing empty reason")
		}
		if want == "offline" && (!strings.Contains(logs.String(), "资源库扫描失败") || !strings.Contains(logs.String(), "不存在")) {
			t.Fatal("missing offline reason")
		}
		var status string
		must(p.QueryRow(ctx, `SELECT status FROM library_roots WHERE id=$1::uuid`, root).Scan(&status))
		if status != want {
			t.Fatal(status, want)
		}
		return logs.String()
	}
	missing := filepath.Join(dir, "unmounted")
	must(os.Rename(rootPath, missing))
	scan("", "offline")
	must(os.Rename(missing, rootPath))
	first := scan("", "ready")
	for _, field := range []string{`"files":4`, `"sources":2`, `"pages":4`} {
		if !strings.Contains(first, field) {
			t.Fatalf("incorrect scan counts, expected %s", field)
		}
	}
	var series, book, source string
	var version int64
	must(p.QueryRow(ctx, `SELECT e.series_id::text,s.book_id::text,s.id::text,s.media_version FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.root_id=$1::uuid AND s.relative_path='SyncFixture'`, root).Scan(&series, &book, &source, &version))
	value, _ := json.Marshal(progress{Source: source, MediaVersion: version, Page: 2, Mode: "single", Direction: "ltr", Fit: "width"})
	check("PUT", "/api/v1/books/"+book+"/progress", string(value), 200)
	visible := func(shelf, search, missing bool) {
		t.Helper()
		for url, want := range map[string]bool{"shelf?root=" + root: shelf, "search?q=SyncFixture": search, "libraries/" + root + "/sources": missing} {
			key := series
			if strings.HasPrefix(url, "libraries") {
				key = source
			}
			if got := check("GET", "/api/v1/"+url, "", 200).Body.String(); strings.Contains(got, key) != want {
				t.Fatalf("%s expected %v: %s", url, want, got)
			}
		}
	}
	move := func(name string, out bool) {
		x, y := filepath.Join(rootPath, name), filepath.Join(dir, name)
		if !out {
			x, y = y, x
		}
		must(os.Rename(x, y))
	}
	visible(true, true, true)
	move("SyncFixture", true)
	scan("", "ready")
	visible(false, false, true)
	check("GET", "/api/v1/shelf/"+series, "", 404)
	config := func(revision, days int, hide bool, code int) {
		check("PUT", "/api/v1/schedules/"+root, fmt.Sprintf(`{"revision":%d,"interval_minutes":60,"enabled":false,"hide_missing":%t,"auto_cleanup":true,"retention_days":%d}`, revision, hide, days), code)
	}
	config(0, 1, false, 400)
	config(0, 0, false, 204)
	visible(true, false, true)
	_, err := p.Exec(ctx, `UPDATE sources SET missing_since=now()-interval '8 days' WHERE id=$1::uuid`, source)
	must(err)
	scan("", "ready")
	visible(true, false, true)
	config(1, 30, true, 204)
	scan("", "ready")
	visible(false, false, true)
	config(2, 7, true, 204)
	move("KeepFixture", true)
	scan("?cleanup=missing", "empty")
	visible(false, false, true)
	move("KeepFixture", false)
	scan("", "ready")
	visible(false, false, false)
	restore := func() {
		move("SyncFixture", false)
		scan("", "ready")
		visible(true, true, true)
		var response struct {
			Progress progress
			Source   struct {
				ID      string
				Version int64 `json:"media_version"`
			}
		}
		must(json.Unmarshal(check("GET", "/api/v1/books/"+book+"/reader", "", 200).Body.Bytes(), &response))
		if response.Progress.Page != 2 || response.Source.ID != source || response.Source.Version != version {
			t.Fatal("source or progress not restored", response)
		}
	}
	restore()
	move("SyncFixture", true)
	scan("", "ready")
	visible(false, false, true)
	scan("?cleanup=missing", "ready")
	visible(false, false, false)
	restore()
}
