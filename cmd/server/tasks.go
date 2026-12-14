package main

import (
	"comicshelf/internal/db"
	"context"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// All queue mutations take the same short transaction lock. Work never runs under it.
func taskLock(ctx context.Context, tx pgx.Tx) error {
	_, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(318704070)`)
	return e
}
func enqueueTask(ctx context.Context, tx pgx.Tx, root, trigger string, actor pgtype.UUID) (string, bool, error) {
	var id string
	e := tx.QueryRow(ctx, `INSERT INTO scan_tasks(root_id,trigger,requested_by) VALUES($1::uuid,$2,$3) ON CONFLICT(root_id) WHERE state IN ('queued','running') DO NOTHING RETURNING id::text`, root, trigger, actor).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		e = tx.QueryRow(ctx, `SELECT id::text FROM scan_tasks WHERE root_id=$1::uuid AND state IN ('queued','running')`, root).Scan(&id)
		// The previous worker may have committed its result between INSERT and SELECT.
		// The queue lock prevents any new claimant, so retrying can only insert once.
		if errors.Is(e, pgx.ErrNoRows) {
			return enqueueTask(ctx, tx, root, trigger, actor)
		}
		return id, false, e
	}
	if e == nil {
		e = audit(ctx, tx, actor, "task.enqueue", id)
	}
	return id, true, e
}
func (a api) enqueueScan(c *gin.Context) {
	if !a.allowObject(c, "root", c.Param("id")) {
		return
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, taskLock(ctx, tx)) {
		return
	}
	id, created, e := enqueueTask(ctx, tx, c.Param("id"), "manual", c.MustGet("admin").(db.AdminRow).ID)
	if failed(c, e) {
		return
	}
	if c.Query("cleanup") == "missing" {
		if c.GetString("role") != "admin" || c.GetBool("token") {
			fail(c, 403, "仅系统管理员可清理缺失记录")
			return
		}
		if !created {
			fail(c, 409, "该目录正在扫描，请完成后再清理")
			return
		}
		_, e = tx.Exec(ctx, `UPDATE scan_tasks SET cleanup_missing=true WHERE id=$1::uuid`, id)
		if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "task.cleanup_missing", id)) {
			return
		}
	}
	var state string
	e = tx.QueryRow(ctx, `SELECT state FROM scan_tasks WHERE id=$1::uuid`, id).Scan(&state)
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	slog.Info("收到资源库扫描请求", "task_id", id, "root_id", c.Param("id"), "state", state, "created", created)
	c.JSON(202, gin.H{"task_id": id, "status": state, "created": created})
}
func (a api) cancelTask(c *gin.Context, byRoot bool) {
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, taskLock(ctx, tx)) {
		return
	}
	column := "id"
	if byRoot {
		column = "root_id"
	}
	var id, state string
	e = tx.QueryRow(ctx, `SELECT id::text,state FROM scan_tasks WHERE `+column+`=$1::uuid AND state IN ('queued','running') FOR UPDATE`, c.Param("id")).Scan(&id, &state)
	if errors.Is(e, pgx.ErrNoRows) {
		fail(c, 409, "任务已结束，刷新后查看结果")
		return
	}
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `UPDATE scan_tasks SET paused=false,cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END,finished_at=CASE WHEN state='queued' THEN now() ELSE finished_at END,note='已请求取消，原索引保留' WHERE id=$1::uuid`, id)
	if e == nil && state == "queued" {
		_, e = tx.Exec(ctx, `UPDATE library_roots r SET scan_note='已取消，原索引保留' FROM scan_tasks t WHERE t.id=$1::uuid AND r.id=t.root_id AND r.status='cancelled'`, id)
	}
	if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "task.cancel", id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	if state == "queued" {
		slog.Info("资源库扫描已取消", "task_id", id, "state", "cancelled", "previous_state", state)
	} else {
		slog.Info("已请求取消资源库扫描", "task_id", id, "previous_state", state)
	}
	c.Status(202)
}
func (a api) tasks(g *gin.RouterGroup) {
	g.POST("/tasks/:id/pause", a.pauseScan)
	g.POST("/tasks/:id/resume", a.pauseScan)
	g.GET("/operations/scan", systemOnly, a.scanSettings)
	g.PUT("/operations/scan", systemOnly, a.scanSettings)
	g.GET("/management", a.management)
	g.GET("/tasks", a.listTasks)
	// A short SSE response reconnects periodically, rechecking session and scope on every connection.
	g.GET("/tasks/events", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Header("X-Accel-Buffering", "no")
		fmt.Fprint(c.Writer, "retry: 5000\nevent: refresh\ndata: {}\n\n")
		c.Writer.Flush()
	})
	g.POST("/tasks/:id/cancel", func(c *gin.Context) { a.cancelTask(c, false) })
	g.POST("/tasks/:id/retry", func(c *gin.Context) {
		ctx := c.Request.Context()
		tx, e := a.pool.Begin(ctx)
		if failed(c, e) {
			return
		}
		defer tx.Rollback(ctx)
		if failed(c, taskLock(ctx, tx)) {
			return
		}
		var root string
		e = tx.QueryRow(ctx, `SELECT root_id::text FROM scan_tasks WHERE id=$1::uuid AND state IN ('failed','cancelled')`, c.Param("id")).Scan(&root)
		if errors.Is(e, pgx.ErrNoRows) {
			fail(c, 409, "仅失败或取消的任务可以重试")
			return
		}
		if failed(c, e) {
			return
		}
		id, created, e := enqueueTask(ctx, tx, root, "retry", c.MustGet("admin").(db.AdminRow).ID)
		if failed(c, e) || failed(c, tx.Commit(ctx)) {
			return
		}
		slog.Info("收到资源库扫描重试请求", "task_id", id, "root_id", root, "created", created)
		c.JSON(202, gin.H{"task_id": id, "created": created})
	})
	g.GET("/schedules", a.listSchedules)
	g.PUT("/schedules/:id", a.saveSchedule)
}
func (a api) listTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	if page > 100000 {
		page = 100000
	}
	state := c.Query("state")
	if state != "" && state != "paused" && state != "queued" && state != "running" && state != "succeeded" && state != "failed" && state != "cancelled" {
		fail(c, 400, "任务状态无效")
		return
	}
	root := c.Query("root")
	if root != "" && !validUUID(root) {
		fail(c, 400, "资源库编号无效")
		return
	}
	where := scopeSQL(c, "t.root_id") + ` AND ($1='' OR CASE WHEN t.paused THEN 'paused' ELSE t.state END=$1) AND ($2='' OR t.root_id::text=$2)`
	var total int
	e := a.pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM scan_tasks t WHERE `+where, state, root).Scan(&total)
	if failed(c, e) {
		return
	}
	rows, e := a.pool.Query(c.Request.Context(), `SELECT t.id::text,t.root_id::text,l.name,r.root_path AS path,t.trigger,CASE WHEN t.paused THEN 'paused' ELSE t.state END AS state,t.available_at,t.attempt,t.cancel_requested,t.created_at,t.started_at,t.finished_at,t.lease_until,t.note,t.result FROM scan_tasks t JOIN library_roots r ON r.id=t.root_id JOIN libraries l ON l.id=r.library_id WHERE `+where+` ORDER BY t.created_at DESC,t.id DESC LIMIT 30 OFFSET $3`, state, root, (page-1)*30)
	if failed(c, e) {
		return
	}
	items, e := pgx.CollectRows(rows, pgx.RowToMap)
	if !failed(c, e) {
		c.JSON(200, gin.H{"items": items, "total": total, "page": page})
	}
}
func (a api) management(c *gin.Context) {
	rows, e := a.pool.Query(c.Request.Context(), `SELECT r.id::text,l.name,r.root_path AS path,r.status,r.scan_note,r.scanned_at,count(s.id) FILTER(WHERE NOT s.missing) AS sources,count(s.id) FILTER(WHERE s.issue<>'' AND NOT s.missing) AS issues,count(s.id) FILTER(WHERE s.missing AND s.cleaned_at IS NULL) AS missing,coalesce(sum(s.page_count) FILTER(WHERE NOT s.missing),0)::bigint AS pages FROM library_roots r JOIN libraries l ON l.id=r.library_id LEFT JOIN sources s ON s.root_id=r.id WHERE `+scopeSQL(c, "r.id")+` GROUP BY r.id,l.name ORDER BY l.name,r.root_path`)
	if failed(c, e) {
		return
	}
	roots, e := pgx.CollectRows(rows, pgx.RowToMap)
	if failed(c, e) {
		return
	}
	rows, e = a.pool.Query(c.Request.Context(), `SELECT state,count(*) AS count FROM scan_tasks WHERE `+scopeSQL(c, "root_id")+` GROUP BY state`)
	if failed(c, e) {
		return
	}
	counts, e := pgx.CollectRows(rows, pgx.RowToMap)
	if !failed(c, e) {
		c.JSON(200, gin.H{"roots": roots, "tasks": counts})
	}
}
func (a api) listSchedules(c *gin.Context) {
	rows, e := a.pool.Query(c.Request.Context(), `SELECT r.id::text AS root_id,l.name,r.root_path AS path,coalesce(s.enabled,false) AS enabled,coalesce(s.watch_enabled,false) AS watch_enabled,
 CASE WHEN NOT coalesce(s.watch_enabled,false) THEN 'off' WHEN s.watch_checked_at IS NULL OR s.watch_checked_at < now()-interval '90 seconds' THEN 'starting' ELSE s.watch_state END AS watch_state,
 coalesce(s.interval_minutes,1440) AS interval_minutes,coalesce(s.revision,0) AS revision,coalesce(s.hide_missing,true) AS hide_missing,coalesce(s.auto_cleanup,false) AS auto_cleanup,coalesce(s.retention_days,0) AS retention_days,s.next_run_at,s.last_enqueued_at FROM library_roots r JOIN libraries l ON l.id=r.library_id LEFT JOIN scan_schedules s ON s.root_id=r.id WHERE `+scopeSQL(c, "r.id")+` ORDER BY l.name,r.root_path`)
	if failed(c, e) {
		return
	}
	items, e := pgx.CollectRows(rows, pgx.RowToMap)
	if !failed(c, e) {
		c.JSON(200, items)
	}
}
func (a api) saveSchedule(c *gin.Context) {
	var in struct {
		Enabled  bool  `json:"enabled"`
		Minutes  int   `json:"interval_minutes"`
		Watch    *bool `json:"watch_enabled"`
		Hide     *bool `json:"hide_missing"`
		Cleanup  *bool `json:"auto_cleanup"`
		Days     *int  `json:"retention_days"`
		Revision int64 `json:"revision"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Minutes < 15 || in.Minutes > 10080 || in.Revision < 0 {
		fail(c, 400, "扫描周期需为15至10080分钟")
		return
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, taskLock(ctx, tx)) {
		return
	}
	if (in.Cleanup != nil || in.Days != nil) && (c.GetString("role") != "admin" || c.GetBool("token")) {
		fail(c, 403, "仅系统管理员可配置缺失清理")
		return
	}
	if in.Days != nil && *in.Days != 0 && *in.Days != 7 && *in.Days != 30 && *in.Days != 90 {
		fail(c, 400, "保留时间仅支持永久、7、30 或 90 天")
		return
	}
	_, e = tx.Exec(ctx, `INSERT INTO scan_schedules(root_id) VALUES($1::uuid) ON CONFLICT DO NOTHING`, c.Param("id"))
	if failed(c, e) {
		return
	}
	tag, e := tx.Exec(ctx, `UPDATE scan_schedules SET enabled=$2,interval_minutes=$3,revision=revision+1,updated_at=now(),
 watch_enabled=coalesce($8::boolean,watch_enabled),
 watch_pending_at=CASE WHEN $8=false THEN NULL ELSE watch_pending_at END,
 watch_checked_at=CASE WHEN $8 IS NOT NULL AND $8<>watch_enabled THEN NULL ELSE watch_checked_at END,
 hide_missing=coalesce($5,hide_missing),auto_cleanup=coalesce($6,auto_cleanup),retention_days=coalesce($7,retention_days),
 next_run_at=CASE WHEN NOT $2 THEN NULL WHEN enabled AND interval_minutes=$3 THEN next_run_at ELSE now()+make_interval(mins=>$3) END
 WHERE root_id=$1::uuid AND revision=$4`, c.Param("id"), in.Enabled, in.Minutes, in.Revision, in.Hide, in.Cleanup, in.Days, in.Watch)
	if failed(c, e) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "计划已被修改，请刷新后重试")
		return
	}
	if failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "schedule.update", c.Param("id"))) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}

type scanClaim struct {
	Options                  scanOptions
	ID, Token, Path, Trigger string
	Attempt                  int
	Root                     pgtype.UUID
}

// Recovery revokes the root fencing token before any replacement can start.
func (a api) claimScan(ctx context.Context) (*scanClaim, error) {
	tx, e := a.pool.Begin(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	if e = taskLock(ctx, tx); e != nil {
		return nil, e
	}
	var cfg scanOptions
	if e = tx.QueryRow(ctx, `SELECT scan FROM nas_settings`).Scan(&cfg); e != nil {
		return nil, e
	}
	locked, e := tx.Query(ctx, `SELECT id FROM scan_tasks WHERE state='running' AND lease_until<now() FOR UPDATE`)
	if e != nil {
		return nil, e
	}
	for locked.Next() {
	}
	e = locked.Err()
	locked.Close()
	if e != nil {
		return nil, e
	}
	_, e = tx.Exec(ctx, `UPDATE library_roots r SET scan_id=NULL,status='failed',scan_note='扫描进程中断，任务等待恢复' FROM scan_tasks t WHERE r.id=t.root_id AND r.scan_id=t.lease_token AND t.state='running' AND t.lease_until<now()`)
	if e != nil {
		return nil, e
	}
	_, e = tx.Exec(ctx, `WITH recovered AS (UPDATE scan_tasks SET state=CASE WHEN cancel_requested THEN 'cancelled' WHEN (NOT $1::boolean OR attempt>=$2::int) THEN 'failed' ELSE 'queued' END,finished_at=CASE WHEN cancel_requested OR (NOT $1::boolean OR attempt>=$2::int) THEN now() ELSE NULL END,available_at=now()+make_interval(secs=>$3::int),lease_token=NULL,lease_until=NULL,note=CASE WHEN cancel_requested THEN '中断后已取消' WHEN (NOT $1::boolean OR attempt>=$2::int) THEN '自动恢复关闭或已达上限，请手动重试' ELSE '进程中断，自动重新排队' END WHERE state='running' AND lease_until<now() RETURNING id,root_id,state,note,attempt), logged AS (INSERT INTO security_events(action,target) SELECT 'task.recover',id::text FROM recovered), events AS (SELECT root_id AS target_id,'scan.status' AS kind,'扫描任务中断' AS title,note AS description,id::text||':'||attempt::text AS event FROM recovered WHERE state<>'cancelled' AND $4::boolean)`+emitSummary, cfg.Recover, cfg.Attempts, cfg.Wait, cfg.Notify)
	if e != nil {
		return nil, e
	}
	rows, e := tx.Query(ctx, `SELECT root_id::text FROM scan_schedules WHERE enabled AND next_run_at<=now() ORDER BY next_run_at LIMIT 100 FOR UPDATE`)
	if e != nil {
		return nil, e
	}
	roots, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	for _, root := range roots {
		_, _, e = enqueueTask(ctx, tx, root, "schedule", pgtype.UUID{})
		if e != nil {
			return nil, e
		}
		_, e = tx.Exec(ctx, `UPDATE scan_schedules SET next_run_at=now()+make_interval(mins=>interval_minutes),last_enqueued_at=now() WHERE root_id=$1::uuid`, root)
		if e != nil {
			return nil, e
		}
	}
	// A queued scan covers earlier changes. A running scan may have passed
	// the changed file already, so leave its pending marker for the next claim.
	rows, e = tx.Query(ctx, `SELECT s.root_id::text FROM scan_schedules s
 WHERE watch_enabled AND watch_pending_at <= now()-interval '4 seconds'
 AND NOT EXISTS (SELECT FROM scan_tasks t WHERE t.root_id=s.root_id AND t.state='running')
 ORDER BY watch_pending_at LIMIT 100 FOR UPDATE OF s`)
	if e != nil {
		return nil, e
	}
	roots, e = pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	for _, root := range roots {
		if _, _, e = enqueueTask(ctx, tx, root, "watch", pgtype.UUID{}); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, `UPDATE scan_schedules SET watch_pending_at=NULL WHERE root_id=$1::uuid`, root); e != nil {
			return nil, e
		}
	}
	var running bool
	if e = tx.QueryRow(ctx, `SELECT count(*) >= $1::int FROM scan_tasks WHERE state='running'`, cfg.Workers).Scan(&running); e != nil {
		return nil, e
	}
	if running {
		return nil, tx.Commit(ctx)
	}
	j := &scanClaim{Options: cfg}
	e = tx.QueryRow(ctx, `UPDATE scan_tasks SET state='running',attempt=attempt+1,started_at=now(),finished_at=NULL,result='{}'::jsonb,lease_token=gen_random_uuid(),lease_until=now()+interval '30 seconds',note='正在只读扫描，完成后一次性提交索引' WHERE id=(SELECT id FROM scan_tasks WHERE state='queued' AND NOT paused AND available_at<=now() ORDER BY created_at,id LIMIT 1) RETURNING id::text,root_id,lease_token::text,trigger,attempt`).Scan(&j.ID, &j.Root, &j.Token, &j.Trigger, &j.Attempt)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, tx.Commit(ctx)
	}
	if e != nil {
		return nil, e
	}
	e = tx.QueryRow(ctx, `UPDATE library_roots SET status='running',started_at=now(),scan_id=$2::uuid,scan_note='' WHERE id=$1 RETURNING root_path`, j.Root, j.Token).Scan(&j.Path)
	if e != nil {
		return nil, e
	}
	if e = audit(ctx, tx, pgtype.UUID{}, "task.start", j.ID); e != nil {
		return nil, e
	}
	return j, tx.Commit(ctx)
}

type scanProgress struct {
	volume, bytesDone, verified, reused, issues   atomic.Int64
	lastHash, speed                               int64
	sample                                        time.Duration
	write                                         sync.Mutex
	files, sources, total, batches, saved, hashed atomic.Int64
}

func (p *scanProgress) update(files, sources, total int) {
	p.files.Store(int64(files))
	p.total.Store(int64(total))
	p.sources.Store(int64(sources))
}

func (a api) refreshScan(ctx context.Context, j *scanClaim, p *scanProgress, log *slog.Logger, elapsed time.Duration, report bool) bool {
	p.write.Lock()
	defer p.write.Unlock()
	sources, total, files := p.sources.Load(), p.total.Load(), p.files.Load()
	batches, saved := p.batches.Load(), p.saved.Load()
	if report {
		log.Info("资源库扫描进度", "files", files, "sources", sources, "total_sources", total, "batches", batches, "saved", saved, "hashed_bytes", p.hashed.Load(), "elapsed_ms", elapsed.Milliseconds())
	}
	note := fmt.Sprintf("已检查 %d 个文件，已解析 %d 个来源，耗时 %d 秒", files, sources, int(elapsed.Seconds()))
	h, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	hashed := p.hashed.Load()
	if dt := elapsed - p.sample; dt >= time.Second {
		p.speed = int64(float64(hashed-p.lastHash) / dt.Seconds())
		p.sample = elapsed
		p.lastHash = hashed
	}
	tag, err := a.pool.Exec(h, `UPDATE scan_tasks SET lease_until=now()+interval '30 seconds',note=$3,
 result=jsonb_build_object('files',$4::bigint,'processed',$5::bigint,'total_sources',$6::bigint,'elapsed_seconds',$7::bigint,'batches',$8::bigint,'saved',$9::bigint,'hashed_bytes',$10::bigint,'mode',$11::text,'volume',$12::bigint,'bytes_done',$13::bigint,'speed',$14::bigint,'reused',$15::bigint,'issues',$16::bigint,'verified',$17::bigint)
 WHERE id=$1::uuid AND lease_token=$2::uuid AND state='running' AND NOT paused AND NOT cancel_requested AND lease_until>clock_timestamp()`, j.ID, j.Token, note, files, sources, total, int64(elapsed/time.Second), batches, saved, hashed, j.Options.Mode, p.volume.Load(), p.bytesDone.Load(), p.speed, p.reused.Load(), p.issues.Load(), p.verified.Load())
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		// The index transaction holds the task row until commit. It checks the lease again before publishing.
		if errors.Is(h.Err(), context.DeadlineExceeded) {
			return true
		}
		log.Warn("扫描任务续期失败")
		return false
	}
	return tag.RowsAffected() == 1
}

func (a api) executeScan(parent context.Context, j *scanClaim) {
	start := time.Now()
	log := slog.With("task_id", j.ID, "root_id", j.Root.String(), "trigger", j.Trigger, "attempt", j.Attempt)
	log.Info("开始扫描资源库")
	var progress scanProgress
	ctx, stopScan := context.WithCancelCause(parent)
	cancel := func() { stopScan(context.Canceled) }
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		nextLog := start.Add(10 * time.Second)
		lastChange := start
		var last int64
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				current := progress.verified.Load() + progress.files.Load() + progress.sources.Load() + progress.total.Load() + progress.saved.Load() + progress.hashed.Load()
				if current != last {
					last, lastChange = current, now
				} else if now.Sub(lastChange) >= 30*time.Minute {
					stopScan(context.DeadlineExceeded)
					return
				}
				if !a.refreshScan(ctx, j, &progress, log, now.Sub(start), !now.Before(nextLog)) {
					cancel()
					return
				}
				if !now.Before(nextLog) {
					nextLog = now.Add(10 * time.Second)
				}
			}
		}
	}()
	a.runScan(ctx, j, &progress, log, start)
	cancel()
	<-done
	finish, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	log = log.With("elapsed_ms", time.Since(start).Milliseconds(), "files", progress.files.Load())
	tx, e := a.pool.Begin(finish)
	if e != nil {
		log.Error("无法开启扫描收尾事务")
		return
	}
	defer tx.Rollback(finish)
	if taskLock(finish, tx) != nil {
		log.Error("无法锁定扫描任务队列")
		return
	}
	if parent.Err() != nil {
		_, e = tx.Exec(finish, `UPDATE scan_tasks SET lease_until=now()-interval '1 second',note='服务停止，等待恢复' WHERE id=$1::uuid AND lease_token=$2::uuid AND state='running'`, j.ID, j.Token)
	} else {
		if j.Options.Recover && j.Attempt < j.Options.Attempts {
			_, e = tx.Exec(finish, `UPDATE scan_tasks t SET state='queued',available_at=now()+make_interval(secs=>$3::int),lease_until=NULL,note='目录离线，等待挂载后重试' FROM library_roots r WHERE t.id=$1::uuid AND t.lease_token=$2::uuid AND t.state='running' AND NOT t.cancel_requested AND r.id=t.root_id AND r.status='offline'`, j.ID, j.Token, j.Options.Wait)
		}
		if e == nil {
			_, e = tx.Exec(finish, `WITH ended AS (UPDATE scan_tasks t SET state=CASE WHEN cancel_requested THEN 'cancelled' ELSE 'failed' END,finished_at=now(),lease_until=NULL,note=CASE WHEN cancel_requested THEN '任务已取消，原索引保留' ELSE r.scan_note END,result=jsonb_build_object('outcome',r.status) FROM library_roots r WHERE t.id=$1::uuid AND t.lease_token=$2::uuid AND t.state='running' AND r.id=t.root_id RETURNING t.id,t.state) INSERT INTO security_events(action,target) SELECT 'task.'||state,id::text FROM ended`, j.ID, j.Token)
		}
	}
	if e == nil && parent.Err() == nil {
		e = notifyFailedScan(finish, tx, j)
		if e == nil && j.Options.Notify {
			_, e = tx.Exec(finish, `WITH events AS (SELECT root_id AS target_id,'scan.status' AS kind,CASE WHEN state='queued' THEN '扫描等待重试' WHEN attempt>1 THEN '恢复扫描完成' ELSE '扫描完成' END AS title,note AS description,$2::text AS event FROM scan_tasks WHERE id=$1::uuid AND lease_token=$2::text::uuid AND state IN ('queued','succeeded'))`+emitSummary, j.ID, j.Token)
		}
	}
	if e == nil {
		e = tx.Commit(finish)
	}
	if e != nil {
		log.Error("无法持久化任务结果")
		return
	}
	// Read the committed outcome so cancellation, recovery and commit races are logged correctly.
	var state, note string
	var result map[string]any
	if err := a.pool.QueryRow(finish, `SELECT state,note,result FROM scan_tasks WHERE id=$1::uuid AND lease_token=$2::uuid`, j.ID, j.Token).Scan(&state, &note, &result); err != nil {
		log.Warn("无法确认扫描结果，任务可能已被接管")
		return
	}
	log = log.With("state", state, "note", note, "result", result)
	switch state {
	case "succeeded":
		log.Info("资源库扫描完成")
	case "cancelled":
		log.Info("资源库扫描已取消")
	case "failed":
		log.Warn("资源库扫描失败")
	default:
		log.Warn("资源库扫描中断，等待恢复")
	}
}
func (a api) runTasks(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { a.runDigests(ctx) })
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		claimCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		j, e := a.claimScan(claimCtx)
		cancel()
		if e != nil && ctx.Err() == nil {
			slog.Error("任务队列暂不可用")
		}
		if j != nil {
			wg.Go(func() { a.executeScan(ctx, j) })
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
