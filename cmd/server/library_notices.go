package main

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Check current permissions both at creation and again before dispatch.
const libraryNoticeAccess = `(u.is_admin OR u.role='admin' OR ((n.kind NOT LIKE 'scan.%' OR u.role='librarian') AND EXISTS(SELECT FROM user_library_access acl WHERE acl.user_id=u.id AND acl.root_id=n.target_id)))`
const visibleNotice = ` (n.user_id IS NULL OR n.user_id=$1) AND (n.kind NOT IN ('library.new','library.update','scan.issue','scan.status') OR EXISTS(SELECT FROM users u WHERE u.id=$1 AND u.enabled AND ` + libraryNoticeAccess + `)) `

func stageLibraryChanges(ctx context.Context, tx pgx.Tx, root pgtype.UUID) error {
	// After unique digest relocation, before the upsert. Ignore mere timestamp changes.
	_, err := tx.Exec(ctx, `CREATE TEMP TABLE scan_changes ON COMMIT DROP AS
 SELECT x.p,x.issue FROM scan_stage x LEFT JOIN sources s ON s.root_id=$1 AND s.relative_path=x.p
 WHERE s.id IS NULL OR s.missing OR s.issue<>x.issue OR s.digest<>x.digest OR (x.digest='' AND s.stamp<>x.stamp) OR s.format<>x.f`, root)
	return err
}

const emitSummary = ` INSERT INTO user_notices(user_id,kind,title,message,target_id,event_key)
 SELECT u.id,n.kind,n.title,l.name||' · '||n.description,n.target_id,
 n.kind||':'||n.target_id::text||':'||n.event||':'||u.id::text
 FROM events n JOIN library_roots r ON r.id=n.target_id JOIN libraries l ON l.id=r.library_id
 JOIN users u ON u.enabled AND ` + libraryNoticeAccess + ` ON CONFLICT(event_key) DO NOTHING`

func notifyLibraryChanges(ctx context.Context, tx pgx.Tx, root pgtype.UUID, token string) error {
	_, err := tx.Exec(ctx, `WITH changed AS (
 UPDATE shelf_series t SET content_updated_at=now() WHERE t.root_id=$1 AND t.id IN (
 SELECT e.series_id FROM scan_changes x JOIN sources s ON s.root_id=$1 AND s.relative_path=x.p
 JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE x.issue='')
 RETURNING t.created_at=now() AS fresh), events AS (
 SELECT $1::uuid AS target_id,CASE WHEN fresh THEN 'library.new' ELSE 'library.update' END AS kind,
 CASE WHEN fresh THEN '新作品已入库' ELSE '书架作品有更新' END AS title,
 count(*)::text||' 部作品' AS description,$2::text AS event FROM changed GROUP BY fresh
 UNION ALL SELECT $1,'scan.issue','资源库扫描异常',count(*)::text||' 个文件解析异常，请查看资源库明细',$2 FROM scan_changes WHERE issue<>'' HAVING count(*)>0)`+emitSummary, root, token)
	return err
}

func notifyFailedScan(ctx context.Context, tx pgx.Tx, j *scanClaim) error {
	_, err := tx.Exec(ctx, `WITH events AS (SELECT root_id AS target_id,'scan.issue' AS kind,'资源库扫描异常' AS title,
 coalesce(nullif(note,''),'扫描失败，请查看扫描任务') AS description,
 coalesce(result->>'outcome','failed')||':'||date_trunc('hour',now())::text AS event FROM scan_tasks
 WHERE id=$1::uuid AND lease_token=$2::uuid AND state='failed')`+emitSummary, j.ID, j.Token)
	return err
}
