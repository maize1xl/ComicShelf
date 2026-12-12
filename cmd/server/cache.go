package main

import (
	"bytes"
	"comicshelf/internal/db"
	"container/list"
	"context"
	"golang.org/x/image/webp"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
)

func cachePath() string { p, _ := filepath.Abs("data/images-v1"); return p }
func (a api) safeCachePath() string {
	p := cachePath()
	if p == "" {
		return ""
	}
	for _, d := range []string{filepath.Dir(p), p} {
		if _, e := os.Lstat(d); os.IsNotExist(e) {
			continue
		}
		if canonical, e := filepath.EvalSymlinks(d); e != nil || canonical != d {
			return ""
		}
	}
	rows, e := a.pool.Query(context.Background(), "SELECT root_path FROM library_roots")
	if e != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if rows.Scan(&d) != nil || within(d, p) || within(p, d) {
			return ""
		}
	}
	if rows.Err() != nil {
		return ""
	}
	return p
}

type memoryImage struct {
	key  string
	data []byte
}
type diskImage struct {
	name  string
	size  int64
	mtime int64
}
type imageCache struct {
	mu       sync.Mutex
	running  int
	changed  chan struct{}
	pending  map[string]bool
	lru      list.List
	memory   map[string]*list.Element
	used     int
	dir      string
	files    []diskImage
	diskUsed int64
	settings db.SettingsRow
}

var cacheName = regexp.MustCompile(`^[0-9a-f]{64}\.webp$`)

func newImageCache(dir string) *imageCache {
	cc := &imageCache{dir: dir, changed: make(chan struct{}), pending: make(map[string]bool), memory: make(map[string]*list.Element)}
	if dir == "" {
		return cc
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return cc
	}
	for _, f := range entries {
		if !cacheName.MatchString(f.Name()) {
			continue
		}
		if info, e := f.Info(); e == nil && info.Mode().IsRegular() {
			cc.files = append(cc.files, diskImage{f.Name(), info.Size(), info.ModTime().UnixNano()})
			cc.diskUsed += info.Size()
		}
	}
	sort.Slice(cc.files, func(i, j int) bool { return cc.files[i].mtime < cc.files[j].mtime })
	return cc
}
func (cc *imageCache) trimMemory(extra int) {
	for cc.lru.Len() > 0 && (cc.used+extra > int(cc.settings.MemoryMb)<<20 || cc.lru.Len() >= 4096) {
		v := cc.lru.Remove(cc.lru.Back()).(memoryImage)
		delete(cc.memory, v.key)
		cc.used -= len(v.data)
	}
}
func (cc *imageCache) room(size int64) bool {
	limit := int64(cc.settings.DiskGb) << 30
	if cc.dir == "" || limit == 0 || size > limit {
		return false
	}
	for cc.diskUsed+size > limit {
		if !cc.settings.AutoClean || len(cc.files) == 0 {
			return false
		}
		v := cc.files[0]
		if err := os.Remove(filepath.Join(cc.dir, v.name)); err != nil && !os.IsNotExist(err) {
			return false
		}
		cc.files = cc.files[1:]
		cc.diskUsed -= v.size
	}
	return true
}
func (cc *imageCache) store(name string, b []byte) {
	size := int64(len(b))
	if !cc.room(size) || os.MkdirAll(cc.dir, 0700) != nil {
		return
	}
	f, e := os.CreateTemp(cc.dir, ".render-")
	if e != nil {
		return
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if f.Close() != nil || e != nil {
		return
	}
	if os.Rename(f.Name(), filepath.Join(cc.dir, name)) != nil {
		return
	}
	cc.diskUsed += size
	cc.files = append(cc.files, diskImage{name, size, 0})
}
func (cc *imageCache) read(name string) []byte {
	if cc.dir == "" || cc.settings.DiskGb == 0 {
		return nil
	}
	p := filepath.Join(cc.dir, name)
	info, e := os.Lstat(p)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 24<<20 {
		return nil
	}
	b, e := os.ReadFile(p)
	if e == nil && len(b) >= 12 {
		if _, e = webp.DecodeConfig(bytes.NewReader(b)); e == nil && int(b[4])|int(b[5])<<8|int(b[6])<<16|int(b[7])<<24 == len(b)-8 {
			return b
		}
	}
	for i, v := range cc.files {
		if v.name == name {
			cc.files = append(cc.files[:i], cc.files[i+1:]...)
			cc.diskUsed -= v.size
			break
		}
	}
	return nil
}

// Protect both cache tiers with the mutex, but release it during native processing.
func (cc *imageCache) get(ctx context.Context, key string, s db.SettingsRow, load func() ([]byte, error)) ([]byte, string, error) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if s.Revision > cc.settings.Revision {
		cc.settings = s
		cc.trimMemory(0)
		cc.room(0)
	}
	name := key + ".webp"
	for {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if el := cc.memory[key]; el != nil {
			cc.lru.MoveToFront(el)
			return el.Value.(memoryImage).data, "memory", nil
		}
		if b := cc.read(name); b != nil {
			cc.keep(key, b)
			return b, "disk", nil
		}
		if !cc.pending[key] && cc.running < int(cc.settings.Workers) {
			break
		}
		wake := cc.changed
		cc.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-wake:
		}
		cc.mu.Lock()
	}
	cc.running++
	cc.pending[key] = true
	cc.mu.Unlock()
	b, e := load()
	cc.mu.Lock()
	cc.running--
	delete(cc.pending, key)
	close(cc.changed)
	cc.changed = make(chan struct{})
	if e == nil {
		cc.keep(key, b)
		cc.store(name, b)
	}
	return b, "miss", e
}
func (cc *imageCache) keep(key string, b []byte) {
	if len(b) > int(cc.settings.MemoryMb)<<20 {
		return
	}
	cc.trimMemory(len(b))
	cc.memory[key] = cc.lru.PushFront(memoryImage{key, b})
	cc.used += len(b)
}
