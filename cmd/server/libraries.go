package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"comicshelf/internal/scanner"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (a api) libraries(g *gin.RouterGroup) {
	g.GET("/directories", directories)
	handler := a.coverHandler()
	g.GET("/sources/:id/cover", handler)
	g.GET("/sources/:id/pages/:page", handler)
	g.GET("/sources/:id/parts/:part/images/:image", handler)
	a.reader(g)
	g.POST("/libraries/:id/cancel", func(c *gin.Context) { a.cancelTask(c, true) })
	a.tasks(g)
	a.catalog(g)
	a.shelf(g)
	g.GET("/libraries", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT r.id::text AS id,l.name,r.root_path AS path,
 coalesce((SELECT CASE WHEN paused THEN 'paused' ELSE state END FROM scan_tasks WHERE root_id=r.id AND state IN ('queued','running')),r.status) AS status,
 (SELECT result || jsonb_build_object('cancelling',cancel_requested,'task_id',id,'available_at',available_at) FROM scan_tasks WHERE root_id=r.id AND state IN ('running','queued')) AS scan_progress,
 r.scanned_at,r.reused,r.scan_ms,r.scan_note,count(s.id) FILTER(WHERE NOT s.missing) AS total,
 count(s.id) FILTER(WHERE s.issue<>'' AND NOT s.missing) AS issues,
 count(s.id) FILTER(WHERE s.missing AND s.cleaned_at IS NULL) AS missing,
 coalesce(sum(s.page_count) FILTER(WHERE NOT s.missing),0)::bigint AS pages
 FROM libraries l JOIN library_roots r ON r.library_id=l.id LEFT JOIN sources s ON s.root_id=r.id WHERE `+scopeSQL(c, "r.id")+` GROUP BY l.id,r.id ORDER BY l.created_at,r.root_path`)
		if failed(c, e) {
			return
		}
		data, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			if c.GetString("role") == "reader" {
				for _, v := range data {
					delete(v, "path")
					delete(v, "scan_note")
					delete(v, "scan_progress")
				}
			}
			c.JSON(200, data)
		}
	})
	g.POST("/libraries", a.addRoot)
	g.GET("/libraries/:id/sources", func(c *gin.Context) {
		var id pgtype.UUID
		if id.Scan(c.Param("id")) != nil {
			fail(c, 400, "资源库编号无效")
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,relative_path AS path,format,page_count AS pages,jsonb_array_length(entries) AS parts,issue,missing,missing_since FROM sources WHERE root_id=$1 AND cleaned_at IS NULL ORDER BY missing,issue<>'' DESC,relative_path`, id)
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
	g.POST("/libraries/:id/scan", a.enqueueScan)
}
func within(parent, child string) bool {
	rel, e := filepath.Rel(parent, child)
	return e == nil && (rel == "." || filepath.IsLocal(rel))
}
func (a api) addRoot(c *gin.Context) {
	var in struct{ Name, Path string }
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "请填写资源库名称和路径")
		return
	}
	name := strings.TrimSpace(in.Name)
	dir, e := scanner.Canonical(strings.TrimSpace(in.Path))
	if e == nil && (within(dir, cachePath()) || within(cachePath(), dir)) {
		fail(c, 409, "资源目录不能与图片缓存重叠")
		return
	}
	if e != nil || name == "" || len([]rune(name)) > 60 {
		fail(c, 400, "请填写 1–60 字的库名和服务端可读的绝对目录，不能选磁盘根目录")
		return
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "LOCK TABLE library_roots IN SHARE ROW EXCLUSIVE MODE")
	if failed(c, e) {
		return
	}
	rows, e := tx.Query(ctx, "SELECT root_path FROM library_roots")
	if failed(c, e) {
		return
	}
	paths, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if failed(c, e) {
		return
	}
	for _, p := range paths {
		if within(p, dir) || within(dir, p) {
			fail(c, 409, "目录已存在或与其他根目录重叠")
			return
		}
	}
	_, e = tx.Exec(ctx, `WITH lib AS (INSERT INTO libraries(name) VALUES($1) ON CONFLICT(name) DO UPDATE SET name=excluded.name RETURNING id) INSERT INTO library_roots(library_id,root_path) SELECT id,$2 FROM lib`, name, dir)
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.Status(204)
}
func scanAccessNote(err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "权限不足，请检查容器用户的目录遍历和文件读取权限"
	case errors.Is(err, fs.ErrNotExist):
		return "目录或文件不存在，请检查挂载及扫描期间的文件变动"
	default:
		return "目录不可用，请检查挂载状态和存储连接"
	}
}

func (a api) runScan(ctx context.Context, j *scanClaim, progress *scanProgress, log *slog.Logger, start time.Time) {
	id, token, dir := j.Root, j.Token, j.Path
	status := "failed"
	note := "扫描中断，保留上次索引"
	defer func() {
		if recover() != nil {
			note = "扫描解析异常，保留上次索引"
			log.Error(note)
		}
		if status == "ready" {
			return
		}
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			status, note = "failed", "连续 30 分钟没有扫描进展，可重试并复用已保存的批次"
		} else if errors.Is(ctx.Err(), context.Canceled) {
			status, note = "cancelled", "扫描中断或已取消，保留上次索引"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			note = "扫描超时，保留上次索引"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := a.pool.Exec(ctx, `UPDATE library_roots SET status=$3,scan_note=$4 WHERE id=$1 AND scan_id=$2::text::uuid`, id, token, status, note)
		if err != nil {
			log.Error("无法更新扫描状态", "note", note)
		}
	}()
	// The request is detached. The scan owns its cancellation and deadline.
	if canonical, e := scanner.Canonical(dir); e != nil || canonical != dir {
		status, note = "offline", scanAccessNote(e)
		return
	}
	batches := &scanBatches{api: a, job: j, progress: progress}
	e := scanner.IndexBatches(j.Options.options(ctx, progress), dir, batches, progress.update)
	if e != nil {
		if errors.Is(e, errScanCheckpoint) {
			note = "无法读取或保存扫描批次，请检查数据库连接和任务状态"
			return
		}
		var pathErr *os.PathError
		if errors.As(e, &pathErr) || errors.Is(e, fs.ErrPermission) {
			status, note = "offline", scanAccessNote(e)
		} else {
			note = "解析中断或超出预算，保留上次索引"
		}
		return
	}
	if batches.saved == 0 {
		status, note = "empty", "未发现支持的漫画文件，保留上次索引"
		return
	}
	// Publish the final counts before the index transaction locks the task row.
	if !a.refreshScan(ctx, j, progress, log, time.Since(start), false) {
		note = "任务已取消或无法续期，保留上次索引"
		return
	}
	log.Info("资源库扫描解析完成，开始提交索引", "sources", batches.saved, "batches", progress.batches.Load())
	if e = a.storeScan(ctx, id, token, batches.saved); e != nil {
		note = "索引提交失败，保留上次索引"
		return
	}
	status = "ready"
}
func (a api) storeScan(ctx context.Context, id pgtype.UUID, token string, expected int) error {
	tx, e := a.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	// Lock the durable task before its root. Cancel and recovery use the same order.
	var taskID string
	e = tx.QueryRow(ctx, `SELECT id::text FROM scan_tasks WHERE root_id=$1 AND lease_token=$2::uuid FOR UPDATE`, id, token).Scan(&taskID)
	if e != nil {
		return e
	}
	// The row lock blocks the heartbeat during publication. Extend only inside this transaction.
	lease, err := tx.Exec(ctx, `UPDATE scan_tasks SET lease_until=clock_timestamp()+interval '10 minutes' WHERE id=$1::uuid AND state='running' AND NOT paused AND NOT cancel_requested AND lease_until>clock_timestamp()`, taskID)
	if err != nil {
		return err
	}
	if lease.RowsAffected() != 1 {
		return errors.New("task lease lost or cancelled")
	}
	if e = shelfLock(ctx, tx); e != nil {
		return e
	}
	tag, e := tx.Exec(ctx, `UPDATE library_roots SET status='ready',scanned_at=now() WHERE id=$1 AND scan_id=$2::text::uuid`, id, token)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return errors.New("stale scan")
	}
	_, e = tx.Exec(ctx, `CREATE TEMP TABLE scan_stage (p text PRIMARY KEY,f text,n integer,entries jsonb,issue text,stamp text,digest text,embedded jsonb,reused boolean) ON COMMIT DROP`)
	if e != nil {
		return e
	}
	tag, e = tx.Exec(ctx, `INSERT INTO scan_stage SELECT p,f,n,entries,issue,stamp,digest,embedded,reused FROM scan_checkpoints WHERE root_id=$1 AND scan_token=$2::uuid`, id, token)
	if e != nil {
		return e
	}
	if expected <= 0 || tag.RowsAffected() != int64(expected) {
		return errors.New("incomplete scan batches")
	}
	if _, e = tx.Exec(ctx, `DELETE FROM scan_checkpoints WHERE root_id=$1`, id); e != nil {
		return e
	}
	// Filling a previously absent digest must not invalidate progress or count as an update.
	if _, e = tx.Exec(ctx, `UPDATE sources s SET digest=x.digest FROM scan_stage x WHERE s.root_id=$1 AND s.relative_path=x.p AND s.stamp=x.stamp AND s.digest='' AND x.digest<>'' AND NOT s.missing AND s.issue='' AND x.issue=''`, id); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `UPDATE scan_stage x SET digest=s.digest FROM sources s WHERE s.root_id=$1 AND s.relative_path=x.p AND s.stamp=x.stamp AND s.digest<>'' AND x.digest='' AND NOT s.missing`, id); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE shelf_series t SET updated_at=now(),revision=revision+1 WHERE EXISTS(SELECT FROM shelf_editions e JOIN shelf_books b ON b.edition_id=e.id JOIN sources s ON s.book_id=b.id LEFT JOIN scan_stage x ON x.p=s.relative_path WHERE e.series_id=t.id AND s.root_id=$1 AND (x.p IS NULL AND NOT s.missing OR x.p IS NOT NULL AND (s.stamp,s.digest,s.issue,s.missing) IS DISTINCT FROM (x.stamp,x.digest,x.issue,false)))`, id)
	if e != nil {
		return e
	}
	// Only relocate a source when its complete content hash is unique on both sides.
	_, e = tx.Exec(ctx, `WITH old AS (SELECT id,relative_path,digest,count(*) OVER(PARTITION BY digest) AS copies FROM sources WHERE root_id=$1 AND digest<>'' AND encoding_hint=''), fresh AS (SELECT p,digest,count(*) OVER(PARTITION BY digest) AS copies FROM scan_stage WHERE digest<>'') UPDATE sources s SET relative_path=f.p FROM old o JOIN fresh f USING(digest) WHERE s.id=o.id AND o.copies=1 AND f.copies=1 AND NOT EXISTS(SELECT FROM scan_stage WHERE p=o.relative_path) AND NOT EXISTS(SELECT FROM sources WHERE root_id=$1 AND relative_path=f.p)`, id)
	if e != nil {
		return e
	}
	if e = stageLibraryChanges(ctx, tx, id); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE library_roots SET scan_note='',scan_ms=greatest(0,extract(epoch from (clock_timestamp()-started_at))*1000)::bigint,reused=(SELECT count(*) FROM scan_stage WHERE reused) WHERE id=$1`, id)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO sources(root_id,relative_path,format,page_count,entries,issue,stamp,digest,embedded) SELECT $1,p,f,n,entries,issue,stamp,digest,embedded FROM scan_stage ON CONFLICT(root_id,relative_path) DO UPDATE SET format=excluded.format,page_count=excluded.page_count,entries=excluded.entries,issue=excluded.issue,missing=false,missing_since=NULL,cleaned_at=NULL,stamp=excluded.stamp,digest=excluded.digest,embedded=excluded.embedded,media_version=CASE WHEN sources.missing AND sources.digest<>'' AND sources.digest=excluded.digest AND sources.format=excluded.format THEN sources.media_version ELSE sources.media_version+1 END WHERE (sources.format,sources.page_count,sources.entries,sources.issue,sources.missing,sources.stamp,sources.digest,sources.embedded) IS DISTINCT FROM (excluded.format,excluded.page_count,excluded.entries,excluded.issue,false,excluded.stamp,excluded.digest,excluded.embedded)`, id)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE sources SET missing=true,missing_since=now() WHERE root_id=$1 AND NOT missing AND NOT EXISTS(SELECT FROM scan_stage WHERE p=relative_path)`, id)
	if e != nil {
		return e
	}
	// Only compact previously missing sources after a successful, nonempty rescan.
	// Keep the source/book identity for bookmarks, manual edits and progress.
	cleaned, e := tx.Exec(ctx, `UPDATE sources s SET cleaned_at=now(),entries='[]',page_count=0,stamp='',issue='',embedded='{}'
 WHERE s.root_id=$1 AND s.missing AND s.cleaned_at IS NULL AND EXISTS(SELECT FROM scan_stage)
 AND (EXISTS(SELECT FROM scan_tasks t WHERE t.id=nullif($2::text,'')::uuid AND t.root_id=s.root_id
      AND t.cleanup_missing AND s.missing_since<t.created_at)
 OR EXISTS(SELECT FROM scan_schedules cfg WHERE cfg.root_id=s.root_id AND cfg.auto_cleanup
      AND cfg.retention_days>0 AND s.missing_since<=now()-make_interval(days=>cfg.retention_days)))`, id, taskID)
	if e != nil {
		return e
	}
	if e = syncShelf(ctx, tx); e != nil {
		return e
	}
	if e = notifyLibraryChanges(ctx, tx, id, token); e != nil {
		return e
	}
	if taskID != "" {
		tag, e := tx.Exec(ctx, `UPDATE scan_tasks t SET state='succeeded',finished_at=now(),lease_until=NULL,note='扫描完成',result=t.result||jsonb_build_object('duplicates',(SELECT count(*)-count(DISTINCT digest) FROM scan_stage WHERE digest<>''),'sources',(SELECT count(*) FROM scan_stage),'issues',(SELECT count(*) FROM scan_stage WHERE issue<>''),'reused',(SELECT count(*) FROM scan_stage WHERE reused),'pages',(SELECT coalesce(sum(n),0) FROM scan_stage),'scan_ms',r.scan_ms,'cleaned',$2::bigint) FROM library_roots r WHERE t.id=$1::uuid AND r.id=t.root_id AND t.lease_until>clock_timestamp()`, taskID, cleaned.RowsAffected())
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return errors.New("task lease expired before commit")
		}
		if e = audit(ctx, tx, pgtype.UUID{}, "task.succeeded", taskID); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}
