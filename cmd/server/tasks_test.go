package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"testing"
)

func testTasks(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	a := api{pool: p}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var root, other string
	must(p.QueryRow(ctx, `SELECT root_id::text FROM sources WHERE relative_path='Book'`).Scan(&root))
	must(p.QueryRow(ctx, `SELECT id::text FROM library_roots WHERE id<>$1::uuid LIMIT 1`, root).Scan(&other))
	enqueue := func(r string) string {
		var v struct {
			ID string `json:"task_id"`
		}
		must(json.Unmarshal(check("POST", "/api/v1/libraries/"+r+"/scan", "{}", 202).Body.Bytes(), &v))
		return v.ID
	}
	state := func(id string) string {
		var s string
		must(p.QueryRow(ctx, `SELECT state FROM scan_tasks WHERE id=$1::uuid`, id).Scan(&s))
		return s
	}
	id := enqueue(root)
	if enqueue(root) != id {
		t.Fatal("dedup failed")
	}
	id2 := enqueue(other)
	check("POST", "/api/v1/tasks/"+id2+"/cancel", "{}", 202)
	if state(id2) != "cancelled" {
		t.Fatal("queued cancel")
	}
	job, e := a.claimScan(ctx)
	must(e)
	if job == nil || job.ID != id {
		t.Fatal("FIFO claim")
	}
	second, e := a.claimScan(ctx)
	must(e)
	if second != nil {
		t.Fatal("global concurrency exceeded")
	}
	// Expired owner cannot commit over replacement; bounded restart recovery.
	old := job
	_, e = p.Exec(ctx, `UPDATE scan_tasks SET lease_until=now()-interval '1 second' WHERE id=$1::uuid`, id)
	must(e)
	job, e = a.claimScan(ctx)
	must(e)
	if job == nil || job.Token == old.Token {
		t.Fatal("lease not fenced")
	}
	if a.storeScan(ctx, old.Root, old.Token, nil) == nil {
		t.Fatal("stale worker committed")
	}
	check("POST", "/api/v1/tasks/"+id+"/cancel", "{}", 202)
	if a.storeScan(ctx, job.Root, job.Token, nil) == nil {
		t.Fatal("cancelled worker committed")
	}
	a.executeScan(ctx, job)
	if state(id) != "cancelled" {
		t.Fatal("running cancel")
	}
	var retried struct {
		ID string `json:"task_id"`
	}
	must(json.Unmarshal(check("POST", "/api/v1/tasks/"+id+"/retry", "{}", 202).Body.Bytes(), &retried))
	job, e = a.claimScan(ctx)
	must(e)
	if job == nil || job.ID != retried.ID {
		t.Fatal("retry")
	}
	a.executeScan(ctx, job)
	if state(job.ID) != "succeeded" {
		t.Fatal("successful job result", state(job.ID))
	}
	check("POST", "/api/v1/tasks/"+job.ID+"/retry", "{}", 409)
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":true,"interval_minutes":1,"revision":0}`, 400)
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":true,"interval_minutes":15,"revision":0}`, 204)
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":true,"interval_minutes":15,"revision":0}`, 409)
	id = enqueue(root)
	_, e = p.Exec(ctx, `UPDATE scan_schedules SET next_run_at=now()-interval '7 days' WHERE root_id=$1::uuid`, root)
	must(e)
	job, e = a.claimScan(ctx)
	must(e)
	if job == nil || job.ID != id {
		t.Fatal("schedule/manual dedup")
	}
	var n int
	must(p.QueryRow(ctx, `SELECT count(*) FROM scan_tasks WHERE root_id=$1::uuid AND state IN ('queued','running')`, root).Scan(&n))
	if n != 1 {
		t.Fatal("schedule catchup storm")
	}
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":false,"interval_minutes":15,"revision":1}`, 204)
	for attempt := 1; attempt <= 3; attempt++ {
		_, e = p.Exec(ctx, `UPDATE scan_tasks SET lease_until=now()-interval '1 second' WHERE id=$1::uuid`, id)
		must(e)
		job, e = a.claimScan(ctx)
		must(e)
		if attempt < 3 && job == nil {
			t.Fatal("recovery missing")
		}
	}
	if job != nil || state(id) != "failed" {
		t.Fatal("unbounded recovery")
	}
	must(p.QueryRow(ctx, `SELECT count(*) FROM security_events WHERE action IN ('task.recover','task.cancel','schedule.update','task.succeeded')`).Scan(&n))
	if n < 7 {
		t.Fatal("missing audit")
	}
	// Simultaneous requests converge on one durable job, including across API instances.
	type outcome struct {
		id  string
		err error
	}
	results := make(chan outcome, 8)
	for i := 0; i < 8; i++ {
		go func() {
			tx, e := p.Begin(ctx)
			if e != nil {
				results <- outcome{err: e}
				return
			}
			defer tx.Rollback(ctx)
			e = taskLock(ctx, tx)
			var v string
			if e == nil {
				v, _, e = enqueueTask(ctx, tx, root, "manual", pgtype.UUID{})
			}
			if e == nil {
				e = tx.Commit(ctx)
			}
			results <- outcome{v, e}
		}()
	}
	var same string
	for i := 0; i < 8; i++ {
		v := <-results
		must(v.err)
		if same != "" && same != v.id {
			t.Fatal("concurrent dedup")
		}
		same = v.id
	}
	check("POST", "/api/v1/tasks/"+same+"/cancel", "{}", 202)
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":true,"interval_minutes":60,"revision":2}`, 204)
	_, e = p.Exec(ctx, `UPDATE scan_schedules SET next_run_at=now()-interval '1 day' WHERE root_id=$1::uuid`, root)
	must(e)
	job, e = a.claimScan(ctx)
	must(e)
	if job == nil {
		t.Fatal("scheduled task missing")
	}
	var trigger string
	must(p.QueryRow(ctx, `SELECT trigger FROM scan_tasks WHERE id=$1::uuid`, job.ID).Scan(&trigger))
	if trigger != "schedule" {
		t.Fatal("schedule trigger")
	}
	a.executeScan(ctx, job)
	if state(job.ID) != "succeeded" {
		t.Fatal("scheduled execution")
	}
	check("PUT", "/api/v1/schedules/"+root, `{"enabled":false,"interval_minutes":60,"revision":3}`, 204)
	t.Run("missing_sources", func(t *testing.T) { testMissingSources(t, p, check) })
	t.Run("watch", func(t *testing.T) { testWatch(t, p, check) })
	enqueue(root) // Intentionally leave a queued job to verify persistence after reopening the pool.
	check("GET", "/api/v1/security/events?kind=tasks", "", 200)
	check("GET", "/api/v1/security/events?before=bad", "", 400)
	check("GET", "/api/v1/management", "", 200)
	check("GET", "/api/v1/tasks?state=failed&page=1", "", 200)
	check("GET", "/api/v1/tasks?state=invalid", "", 400)
	check("GET", "/api/v1/tasks?root=bad", "", 400)
	check("GET", "/api/v1/schedules", "", 200)
	if check("GET", "/api/v1/tasks/events", "", 200).Header().Get("Content-Type") != "text/event-stream" {
		t.Fatal("SSE")
	}
	fmt.Println("PASS tasks: durable queue, dedup, global concurrency, cancellation, retry, stale-worker fencing, bounded crash recovery, schedule CAS/catchup/dedup, audit and SSE")
}
