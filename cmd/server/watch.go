package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"comicshelf/internal/scanner"
	"github.com/fsnotify/fsnotify"
	"github.com/jackc/pgx/v5"
)

type watchRoot struct{ ID, Path string }

func (a api) runWatchers(ctx context.Context) {
	active := map[watchRoot]context.CancelFunc{}
	var workers sync.WaitGroup
	defer workers.Wait()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		rows, err := a.pool.Query(ctx, `SELECT r.id::text,r.root_path FROM library_roots r JOIN scan_schedules s ON s.root_id=r.id WHERE s.watch_enabled`)
		if err == nil {
			roots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[watchRoot])
			if err == nil {
				wanted := make(map[watchRoot]bool, len(roots))
				for _, r := range roots {
					wanted[r] = true
					if active[r] != nil {
						continue
					}
					child, cancel := context.WithCancel(ctx)
					active[r] = cancel
					workers.Go(func() { a.monitorRoot(child, r) })
				}
				for r, cancel := range active {
					if !wanted[r] {
						cancel()
						delete(active, r)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (a api) reportWatch(ctx context.Context, r watchRoot, state string, changed bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := a.pool.Exec(ctx, `UPDATE scan_schedules SET watch_state=$2, watch_checked_at=now(),
 watch_pending_at=CASE WHEN $3 THEN now() ELSE watch_pending_at END
 WHERE root_id=$1::uuid AND watch_enabled`, r.ID, state, changed)
	return err
}

func (a api) monitorRoot(ctx context.Context, r watchRoot) {
	for ctx.Err() == nil {
		a.watchTree(ctx, r)
		if ctx.Err() != nil {
			return
		}
		_ = a.reportWatch(ctx, r, "retry", false)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

type watchedTree struct {
	watcher *fsnotify.Watcher
	dirs    map[string]bool
}

func (tree watchedTree) add(ctx context.Context, dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.IsDir() {
			return nil
		}
		if path != dir && scanner.IgnoreName(d.Name()) {
			return fs.SkipDir
		}
		if tree.dirs[path] {
			return nil
		}
		if err := tree.watcher.Add(path); err != nil {
			return err
		}
		tree.dirs[path] = true
		return nil
	})
}

func (a api) watchTree(ctx context.Context, r watchRoot) {
	dir, err := scanner.Canonical(r.Path)
	if err != nil || dir != r.Path {
		return
	}
	initial, err := os.Stat(dir)
	if err != nil {
		return
	}
	w, err := fsnotify.NewBufferedWatcher(1024)
	if err != nil {
		return
	}
	defer w.Close()
	tree := watchedTree{w, map[string]bool{}}
	if tree.add(ctx, dir) != nil || !tree.dirs[dir] {
		return
	}
	// Reconcile changes made during downtime or before registration completed.
	dirty := a.reportWatch(ctx, r, "active", true) != nil
	flush := time.NewTicker(time.Second)
	defer flush.Stop()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.Errors:
			return // Includes queue overflow. Reconnect and reconcile.
		case <-heartbeat.C:
			now, err := os.Lstat(dir)
			if err != nil || !os.SameFile(initial, now) {
				return
			}
			if a.reportWatch(ctx, r, "active", dirty) == nil {
				dirty = false
			}
		case <-flush.C:
			if dirty && a.reportWatch(ctx, r, "active", true) == nil {
				dirty = false
			}
		case event, ok := <-w.Events:
			if !ok {
				return
			}
			name := filepath.Clean(event.Name)
			if event.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			if tree.dirs[name] && event.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				if name == dir {
					return
				}
				// Discard stale watches under a moved subtree, including moves out of the library.
				for path := range tree.dirs {
					rel, err := filepath.Rel(name, path)
					if err == nil && filepath.IsLocal(rel) {
						_ = w.Remove(path)
						delete(tree.dirs, path)
					}
				}
				dirty = true
				continue
			}
			if !tree.dirs[filepath.Dir(name)] || scanner.IgnoreName(filepath.Base(name)) {
				continue
			}
			if event.Has(fsnotify.Create) {
				info, err := os.Lstat(name)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					return
				}
				if info.IsDir() {
					if tree.add(ctx, name) != nil {
						return
					}
					dirty = true
					continue
				}
				if !info.Mode().IsRegular() {
					continue
				}
			}
			if scanner.WatchFile(filepath.Base(name)) {
				dirty = true
			}
		}
	}
}
