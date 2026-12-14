package main

import (
	"comicshelf/internal/db"
	"comicshelf/internal/scanner"
	"context"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/time/rate"
	"log/slog"
	"sync/atomic"
	"time"
)

type scanOptions struct {
	Mode     string `json:"mode"`
	Workers  int    `json:"workers"`
	Rate     int    `json:"rate"`
	Batch    int    `json:"batch"`
	MiB      int    `json:"mib"`
	AutoHash bool   `json:"autoHash"`
	Yield    bool   `json:"yield"`
	Notify   bool   `json:"notify"`
	Recover  bool   `json:"recover"`
	Attempts int    `json:"attempts"`
	Wait     int    `json:"wait"`
}

func (s scanOptions) valid() bool {
	return (s.Mode == "quick" || s.Mode == "standard" || s.Mode == "deep") && s.Workers >= 1 && s.Workers <= 4 && s.Rate >= 0 && s.Rate <= 2048 && s.Batch >= 1 && s.Batch <= 256 && s.MiB >= 1 && s.MiB <= 16384 && s.Attempts >= 1 && s.Attempts <= 20 && s.Wait >= 0 && s.Wait <= 3600
}
func systemOnly(c *gin.Context) {
	if c.GetString("role") != "admin" || c.GetBool("token") {
		fail(c, 403, "仅限系统管理员")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Next()
}
func (a api) scanSettings(c *gin.Context) {
	ctx := c.Request.Context()
	var s scanOptions
	if c.Request.Method == "PUT" {
		if c.ShouldBindJSON(&s) != nil || !s.valid() {
			fail(c, 400, "扫描参数超出范围")
			return
		}
		_, e := a.pool.Exec(ctx, `UPDATE nas_settings SET scan=$1`, s)
		if !failed(c, e) {
			c.Status(204)
		}
		return
	}
	var pending int64
	e := a.pool.QueryRow(ctx, `SELECT scan,(SELECT count(*) FROM sources WHERE digest='' AND NOT missing AND issue='') FROM nas_settings`).Scan(&s, &pending)
	if !failed(c, e) {
		c.JSON(200, gin.H{"scan": s, "pending": pending})
	}
}
func (a api) pauseScan(c *gin.Context) {
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, taskLock(ctx, tx)) {
		return
	}
	pause := c.FullPath() == "/api/v1/tasks/:id/pause"
	id := c.Param("id")
	action, note := "task.resume", "等待继续扫描"
	if pause {
		action, note = "task.pause", "已暂停，保留已保存批次"
	}
	var root string
	e = tx.QueryRow(ctx, `UPDATE scan_tasks SET paused=$2,note=$3,attempt=attempt-CASE WHEN state='running' THEN 1 ELSE 0 END,state='queued',lease_token=NULL,lease_until=NULL,available_at=now() WHERE id=$1::uuid AND state IN ('running','queued') AND NOT cancel_requested AND paused<>$2 RETURNING root_id::text`, id, pause, note).Scan(&root)
	if e == pgx.ErrNoRows {
		fail(c, 409, "任务状态已变化，请刷新")
		return
	}
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `UPDATE library_roots SET scan_id=NULL,status='cancelled',scan_note=$2 WHERE id=$1::uuid`, root, note)
	if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, action, id)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}

var readingUntil atomic.Int64
var hashBudget = rate.NewLimiter(rate.Inf, 128<<10)

func (s scanOptions) throttle(ctx context.Context, n int) error {
	speed := s.Rate
	if s.Yield && time.Now().Unix() < readingUntil.Load() {
		if speed == 0 {
			speed = 50
		}
		speed = max(1, speed/4)
	}
	limit := rate.Inf
	if speed > 0 {
		limit = rate.Limit(int64(speed) << 20)
	}
	if hashBudget.Limit() != limit {
		hashBudget.SetLimit(limit)
	}
	return hashBudget.WaitN(ctx, n)
}
func (s scanOptions) options(ctx context.Context, p *scanProgress) context.Context {
	return scanner.WithBatchOptions(ctx, scanner.BatchOptions{Quick: s.Mode == "quick", Deep: s.Mode == "deep", Count: s.Batch, Bytes: int64(s.MiB) << 20, Throttle: s.throttle, Volume: func(total, done int64) { p.volume.Store(total); p.bytesDone.Store(done) }, Verified: func() { p.verified.Add(1) }})
}

// Claim one missing digest at a time. An interrupted claim becomes eligible again automatically.
func (a api) fillDigest(ctx context.Context) bool {
	var s scanOptions
	var id, dir string
	var v scanner.Item
	var version int64
	e := a.pool.QueryRow(ctx, `WITH candidate AS (SELECT s.id,r.root_path,n.scan FROM sources s JOIN library_roots r ON r.id=s.root_id CROSS JOIN nas_settings n WHERE (n.scan->>'autoHash')::boolean AND s.digest='' AND NOT s.missing AND s.issue='' AND s.stamp<>'' AND s.hash_after<=now() AND NOT EXISTS(SELECT FROM scan_tasks t WHERE t.root_id=s.root_id AND t.state IN ('running','queued')) ORDER BY s.root_id,s.id LIMIT 1 FOR UPDATE OF s SKIP LOCKED) UPDATE sources s SET hash_after=now()+interval '15 minutes' FROM candidate c WHERE s.id=c.id RETURNING s.id::text,c.root_path,c.scan,s.relative_path,s.format,s.entries,s.stamp,s.media_version`).Scan(&id, &dir, &s, &v.Path, &v.Format, &v.Entries, &v.Stamp, &version)
	if e != nil {
		return false
	}
	digest, e := scanner.Digest(s.options(ctx, &scanProgress{}), dir, v)
	if ctx.Err() != nil {
		return false
	}
	if e != nil {
		slog.Warn("后台校验暂未完成")
		return true
	}
	_, e = a.pool.Exec(ctx, `UPDATE sources SET digest=$2,hash_after='-infinity' WHERE id=$1::uuid AND digest='' AND stamp=$3 AND media_version=$4 AND relative_path=$5 AND NOT missing AND issue=''`, id, digest, v.Stamp, version, v.Path)
	return e == nil
}
func (a api) runDigests(ctx context.Context) {
	for ctx.Err() == nil {
		if !a.fillDigest(ctx) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}
}
