package main

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A queued scan is not an imported book. Resolve the exact downloaded subtree.
func ptReconcileImport(ctx context.Context, conn *pgxpool.Conn, id string) error {
	var scanState, relative, root, importState string
	e := conn.QueryRow(ctx, `SELECT coalesce(t.state,'missing'),d.content_relative,coalesce(d.root_id::text,''),d.import_state FROM pt_downloads d LEFT JOIN scan_tasks t ON t.id=d.scan_task_id WHERE d.id=$1::uuid`, id).Scan(&scanState, &relative, &root, &importState)
	if e != nil {
		return e
	}
	if importState != "scanning" {
		return nil
	}
	if scanState == "queued" || scanState == "running" {
		_, e = conn.Exec(ctx, `UPDATE pt_downloads SET updated_at=now() WHERE id=$1::uuid`, id)
		return e
	}
	state, note, series := "failed", "入库扫描失败或已取消，可由管理员重试", ""
	if scanState == "succeeded" {
		note = "扫描已结束，但未找到对应漫画，请核对格式及路径映射后重试"
		if relative != "" && root != "" {
			e = conn.QueryRow(ctx, `SELECT e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.root_id=$1::uuid AND NOT s.missing AND (s.relative_path=$2 OR starts_with(s.relative_path,$2||'/') OR $2='.') ORDER BY s.relative_path LIMIT 1`, root, relative).Scan(&series)
			if e != nil && e != pgx.ErrNoRows {
				return e
			}
			if e == nil {
				state = "indexed"
				note = "下载内容已完成索引，可进入作品阅读"
			}
		}
	}
	tx, e := conn.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, `UPDATE pt_downloads SET import_state=$2,result_series_id=NULLIF($3,'')::uuid,note=$4,updated_at=now() WHERE id=$1::uuid AND import_state='scanning'`, id, state, series, note)
	if e != nil {
		return e
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	_, e = tx.Exec(ctx, `INSERT INTO user_notices(user_id,kind,title,message,target_id,event_key) SELECT r.user_id,'pt.import',CASE WHEN $2='indexed' THEN '漫画已入库' ELSE '漫画入库需要处理' END,$3,$1::uuid,'pt.import:'||$1||':'||r.user_id::text||':'||$2 FROM pt_download_requests r WHERE r.download_id=$1::uuid ON CONFLICT(event_key) DO NOTHING`, id, state, note)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
