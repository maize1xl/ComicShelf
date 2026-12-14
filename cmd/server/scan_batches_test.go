package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"comicshelf/internal/scanner"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testScanBatches(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for i := range 35 {
		folder := filepath.Join(dir, fmt.Sprintf("batch-%02d", i))
		must(os.Mkdir(folder, 0700))
		must(os.WriteFile(filepath.Join(folder, "1.jpg"), []byte{byte(i)}, 0600))
	}
	data, _ := json.Marshal(map[string]string{"name": "分批测试", "path": dir})
	check("POST", "/api/v1/libraries", string(data), 204)
	var root string
	must(p.QueryRow(ctx, `SELECT id::text FROM library_roots WHERE root_path=$1`, dir).Scan(&root))
	check("POST", "/api/v1/libraries/"+root+"/scan", "{}", 202)
	a := api{pool: p}
	job, err := a.claimScan(ctx)
	must(err)
	if job == nil || job.Path != dir {
		t.Fatal("missing batch claim")
	}
	b := &scanBatches{api: a, job: job, progress: &scanProgress{}}
	partial, cancel := context.WithCancel(ctx)
	defer cancel()
	err = scanner.IndexBatches(partial, dir, b, func(files, done, total int) {
		if done == 33 {
			if total != 35 || files != 35 {
				t.Fatal("wrong totals")
			}
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || b.saved != 32 || b.progress.hashed.Load() != 33 {
		t.Fatalf("partial batch saved=%d err=%v", b.saved, err)
	}
	var published, staged int
	var changed, removed string
	must(p.QueryRow(ctx, `SELECT (SELECT count(*) FROM sources WHERE root_id=$1),count(*),min(p),max(p) FROM scan_checkpoints WHERE root_id=$1`, job.Root).Scan(&published, &staged, &changed, &removed))
	if published != 0 || staged != 32 {
		t.Fatalf("partial publish %d/%d", published, staged)
	}
	must(os.WriteFile(filepath.Join(dir, changed, "2.jpg"), []byte("new"), 0600))
	must(os.Rename(filepath.Join(dir, removed), filepath.Join(dir, ".hidden-batch")))
	_, err = p.Exec(ctx, `UPDATE scan_tasks SET lease_until=now()-interval '1 second' WHERE id=$1::uuid`, job.ID)
	must(err)
	next, err := a.claimScan(ctx)
	must(err)
	if next == nil || next.Token == job.Token {
		t.Fatal("missing resumed claim")
	}
	if b.Save(ctx, []scanner.Item{{Path: changed}}) == nil {
		t.Fatal("stale batch accepted")
	}
	check("POST", "/api/v1/tasks/"+next.ID+"/pause", "{}", 204)
	if j, e := a.claimScan(ctx); e != nil || j != nil {
		t.Fatal("paused claim", e)
	}
	check("POST", "/api/v1/tasks/"+next.ID+"/resume", "{}", 204)
	next, err = a.claimScan(ctx)
	must(err)
	if next == nil {
		t.Fatal("resume failed")
	}
	a.executeScan(ctx, next)
	var reused, pages int
	must(p.QueryRow(ctx, `SELECT (result->>'reused')::int,(result->>'pages')::int,(result->>'sources')::int,(SELECT count(*) FROM scan_checkpoints WHERE root_id=$1) FROM scan_tasks WHERE id=$2::uuid AND state='succeeded'`, job.Root, next.ID).Scan(&reused, &pages, &published, &staged))
	if reused != 30 || pages != 35 || published != 34 || staged != 0 {
		t.Fatalf("unexpected resumed counts reuse=%d pages=%d sources=%d staged=%d", reused, pages, published, staged)
	}
	// New pages are published before hashing. Filling the digest leaves media versions intact.
	must(os.WriteFile(filepath.Join(dir, changed, "3.jpg"), []byte("third"), 0600))
	scan := func(mode string) {
		check("POST", "/api/v1/libraries/"+root+"/scan", "{}", 202)
		j, e := a.claimScan(ctx)
		must(e)
		if j == nil || j.Path != dir {
			t.Fatal("missing job")
		}
		j.Options.Mode = mode
		a.executeScan(ctx, j)
	}
	scan("quick")
	var version, after int64
	var hash string
	read := func(dest *int64) {
		must(p.QueryRow(ctx, `SELECT media_version,digest FROM sources WHERE root_id=$1 AND relative_path=$2 AND page_count=3`, job.Root, changed).Scan(dest, &hash))
	}
	read(&version)
	if hash != "" {
		t.Fatal("quick scan hashed")
	}
	for i := 0; i < 100 && hash == ""; i++ {
		if !a.fillDigest(ctx) {
			break
		}
		read(&after)
	}
	if len(hash) != 64 || version != after {
		t.Fatal("missing or invalid background digest", hash, version, after)
	}
	scan("standard")
	read(&after)
	if version != after {
		t.Fatal("hash refill invalidated progress")
	}
	scan("deep")
	var bad bool
	must(p.QueryRow(ctx, `SELECT issue<>'' FROM sources WHERE root_id=$1 AND relative_path=$2`, job.Root, changed).Scan(&bad))
	if !bad {
		t.Fatal("corrupt page missed")
	}

}
