package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testWatch(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := api{pool: p}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "watch")
	must(os.MkdirAll(filepath.Join(dir, "Anchor"), 0700))
	must(os.WriteFile(filepath.Join(dir, "Anchor", "1.png"), []byte("anchor"), 0600))
	must(os.WriteFile(filepath.Join(dir,"Anchor","3.png"),[]byte("anchor2"),0600))
	data, _ := json.Marshal(map[string]string{"name": "监听测试", "path": dir})
	check("POST", "/api/v1/libraries", string(data), 204)
	var id string
	must(p.QueryRow(ctx, `SELECT id::text FROM library_roots WHERE root_path=$1`, dir).Scan(&id))
	url := "/api/v1/schedules/" + id
	check("PUT", url, `{"watch_enabled":true,"enabled":false,"interval_minutes":60,"revision":0}`, 204)
	must(os.Rename(dir, dir+"-offline"))
	done := make(chan struct{})
	go func() { defer close(done); a.runWatchers(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("watcher did not stop")
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var retry bool
		must(p.QueryRow(ctx, `SELECT watch_state='retry' FROM scan_schedules WHERE root_id=$1::uuid`, id).Scan(&retry))
		if retry {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("offline state not reported")
		}
		time.Sleep(50 * time.Millisecond)
	}
	must(os.Rename(dir+"-offline", dir))
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			var pending bool
			must(p.QueryRow(ctx, `SELECT watch_pending_at IS NOT NULL AND watch_state='active' FROM scan_schedules WHERE root_id=$1::uuid`, id).Scan(&pending))
			if pending {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("missing watch event")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	age := func() {
		_, err := p.Exec(ctx, `UPDATE scan_schedules SET watch_pending_at=watch_pending_at-interval '10 seconds' WHERE root_id=$1::uuid`, id)
		must(err)
	}
	claim := func(want bool) *scanClaim {
		t.Helper()
		j, err := a.claimScan(ctx)
		must(err)
		if (j != nil) != want || j != nil && j.Path != dir {
			t.Fatalf("claim %v want %v", j, want)
		}
		return j
	}
	wait()
	claim(false)
	age()
	first := claim(true)
	var trigger string
	must(p.QueryRow(ctx, `SELECT trigger FROM scan_tasks WHERE id=$1::uuid`, first.ID).Scan(&trigger))
	if trigger != "watch" {
		t.Fatal(trigger)
	}
	folder := filepath.Join(dir, "系列", "第一卷")
	must(os.MkdirAll(folder, 0700))
	page := filepath.Join(folder, "1.jpg")
	for i := 0; i < 8; i++ {
		must(os.WriteFile(page, []byte{byte(i)}, 0600))
	}
	wait()
	age()
	claim(false)
	a.executeScan(ctx, first)
	scan := func() { t.Helper(); wait(); age(); a.executeScan(ctx, claim(true)); claim(false) }
	scan()
	verify := func(path string, missing bool) {
		t.Helper()
		var got bool
		must(p.QueryRow(ctx, `SELECT missing FROM sources WHERE root_id=$1::uuid AND relative_path=$2`, id, path).Scan(&got))
		if got != missing {
			t.Fatal(path, got)
		}
	}
	verify("系列/第一卷", false)
	must(os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("ignore"), 0600))
	must(os.Mkdir(filepath.Join(dir, ".hidden"), 0700))
	time.Sleep(1200 * time.Millisecond)
	age()
	claim(false)
	must(os.WriteFile(page, []byte("changed"), 0600))
	must(os.WriteFile(filepath.Join(dir,"Anchor","3.png"),[]byte("updated anchor"),0600))
	scan()
	must(os.Remove(page))
	scan()
	verify("系列/第一卷", true)
	must(os.WriteFile(page, []byte("changed"), 0600))
	scan()
	verify("系列/第一卷", false)
	must(os.Rename(folder, filepath.Join(dir, "系列", "第二卷")))
	scan()
	verify("系列/第二卷", false)
	var kinds int
	must(p.QueryRow(ctx, `SELECT count(DISTINCT kind) FROM user_notices WHERE target_id=$1::uuid AND kind IN ('library.new','library.update')`, id).Scan(&kinds))
	if kinds != 2 {
		t.Fatal("missing library notices", kinds)
	}
	must(os.WriteFile(filepath.Join(dir, "系列", "第二卷", "2.jpg"), []byte("new"), 0600))
	wait()
	check("PUT", url, `{"enabled":true,"interval_minutes":60,"revision":1}`, 204)
	_, err := p.Exec(ctx, `UPDATE scan_schedules SET next_run_at=now()-interval '1 minute' WHERE root_id=$1::uuid`, id)
	must(err)
	age()
	joint := claim(true)
	must(p.QueryRow(ctx, `SELECT trigger FROM scan_tasks WHERE id=$1::uuid`, joint.ID).Scan(&trigger))
	if trigger != "schedule" {
		t.Fatal(trigger)
	}
	a.executeScan(ctx, joint)
	claim(false)
	must(os.WriteFile(filepath.Join(dir, "Anchor", "2.jpg"), []byte("last"), 0600))
	wait()
	check("PUT", url, `{"watch_enabled":false,"enabled":false,"interval_minutes":60,"revision":2}`, 204)
	age()
	claim(false)
}
