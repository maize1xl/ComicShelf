package main

import (
	"context"
	"errors"
	"time"

	"comicshelf/internal/scanner"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var errScanCheckpoint = errors.New("scan checkpoint unavailable")

type scanBatches struct {
	api      api
	job      *scanClaim
	progress *scanProgress
	saved    int
}

func (b *scanBatches) ReadBytes(n int) { b.progress.hashed.Add(int64(n)) }

func (b *scanBatches) Load(ctx context.Context, paths []string) (map[string]scanner.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Preserve the live encoding override. The scanner still checks stamps before reuse.
	rows, err := b.api.pool.Query(ctx, `SELECT relative_path,format,page_count,entries,issue,stamp,digest,embedded,encoding_hint FROM sources s WHERE root_id=$1 AND NOT missing AND relative_path=ANY($2::text[])
 AND NOT EXISTS(SELECT 1 FROM scan_checkpoints c WHERE c.root_id=s.root_id AND c.p=s.relative_path AND c.encoding_hint=s.encoding_hint)
 UNION ALL
 SELECT c.p,c.f,c.n,c.entries,c.issue,c.stamp,c.digest,c.embedded,c.encoding_hint FROM scan_checkpoints c
 LEFT JOIN sources s ON s.root_id=c.root_id AND s.relative_path=c.p
 WHERE c.root_id=$1 AND c.p=ANY($2::text[]) AND c.encoding_hint=coalesce(s.encoding_hint,'')`, b.job.Root, paths)
	if err != nil {
		return nil, errScanCheckpoint
	}
	defer rows.Close()
	prior := make(map[string]scanner.Item, len(paths))
	for rows.Next() {
		var v scanner.Item
		if rows.Scan(&v.Path, &v.Format, &v.Count, &v.Entries, &v.Issue, &v.Stamp, &v.Digest, &v.Embedded, &v.Encoding) != nil {
			return nil, errScanCheckpoint
		}
		prior[v.Path] = v
	}
	if rows.Err() != nil {
		return nil, errScanCheckpoint
	}
	return prior, nil
}

func (b *scanBatches) Save(ctx context.Context, items []scanner.Item) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := b.api.pool.Begin(ctx)
	if err != nil {
		return errScanCheckpoint
	}
	defer tx.Rollback(ctx)
	j := b.job
	// Fence stale workers before replacing any previously committed batch.
	var valid bool
	if tx.QueryRow(ctx, `SELECT state='running' AND NOT paused AND NOT cancel_requested AND lease_until>clock_timestamp() FROM scan_tasks WHERE id=$1::uuid AND root_id=$2 AND lease_token=$3::uuid FOR UPDATE`, j.ID, j.Root, j.Token).Scan(&valid) != nil || !valid {
		return errScanCheckpoint
	}
	paths := make([]string, len(items))
	for i := range items {
		paths[i] = items[i].Path
	}
	if _, err = tx.Exec(ctx, `DELETE FROM scan_checkpoints WHERE root_id=$1 AND p=ANY($2::text[])`, j.Root, paths); err != nil {
		return errScanCheckpoint
	}
	var token pgtype.UUID
	if token.Scan(j.Token) != nil {
		return errScanCheckpoint
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"scan_checkpoints"}, []string{"root_id", "scan_token", "p", "f", "n", "entries", "issue", "stamp", "digest", "embedded", "encoding_hint", "reused"}, pgx.CopyFromSlice(len(items), func(i int) ([]any, error) {
		v := items[i]
		if v.Entries == nil {
			v.Entries = []string{}
		}
		return []any{j.Root, token, v.Path, v.Format, v.Count, v.Entries, v.Issue, v.Stamp, v.Digest, v.Embedded, v.Encoding, v.Reused}, nil
	}))
	if err != nil || tx.Commit(ctx) != nil {
		return errScanCheckpoint
	}
	for _, v := range items {
		if v.Reused {
			b.progress.reused.Add(1)
		}
		if v.Issue != "" {
			b.progress.issues.Add(1)
		}
	}
	b.saved += len(items)
	b.progress.saved.Store(int64(b.saved))
	b.progress.batches.Add(1)
	return nil
}
