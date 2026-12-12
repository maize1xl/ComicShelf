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
	"time"

	"github.com/gin-gonic/gin"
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
	mu          sync.Mutex
	running     int
	changed     chan struct{}
	pending     map[string]bool
	lru         list.List
	memory      map[string]*list.Element
	used        int
	dir         string
	files       []diskImage
	diskUsed    int64
	settings    db.SettingsRow
	lastSweep   time.Time
	generation  uint64
	memoryHits  uint64
	diskHits    uint64
	misses      uint64
	failures    uint64
	backend     imageBackend
	redisHits   uint64
	redisErrors uint64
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
	cc.files = append(cc.files, diskImage{name, size, time.Now().UnixNano()})
}
func (cc *imageCache) read(name string) []byte {
	if cc.dir == "" || cc.settings.DiskGb == 0 {
		return nil
	}
	p := filepath.Join(cc.dir, name)
	info, e := os.Lstat(p)
	if e != nil && !os.IsNotExist(e) || e == nil && !info.Mode().IsRegular() {
		return nil
	}
	var b []byte
	if e == nil && info.Size() <= 24<<20 {
		b, e = os.ReadFile(p)
	}
	if e == nil && len(b) >= 12 {
		if _, e = webp.DecodeConfig(bytes.NewReader(b)); e == nil && int(b[4])|int(b[5])<<8|int(b[6])<<16|int(b[7])<<24 == len(b)-8 {
			return b
		}
	}
	for i, v := range cc.files {
		if v.name == name {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return nil
			}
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
	if cc.settings.AutoClean && time.Since(cc.lastSweep) >= time.Minute {
		cc.expire(time.Now())
	}
	name := key + ".webp"
	for {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if el := cc.memory[key]; el != nil {
			cc.memoryHits++
			cc.lru.MoveToFront(el)
			return el.Value.(memoryImage).data, "memory", nil
		}
		if b := cc.read(name); b != nil {
			cc.diskHits++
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
	cc.misses++
	generation := cc.generation
	cc.running++
	cc.pending[key] = true
	cc.mu.Unlock()
	var b []byte
	var e error
	var token string
	var backendErr error
	hit := "miss"
	if cc.backend != nil {
		b, token, backendErr = cc.backend.Get(ctx, key)
		if len(b) > 0 && validCachedImage(b) {
			hit = "redis"
		} else {
			b = nil
		}
	}
	if b == nil {
		b, e = load()
		if e == nil && cc.backend != nil {
			if err := cc.backend.Set(ctx, key, token, b); err != nil {
				backendErr = err
			}
		}
	}
	cc.mu.Lock()
	if hit == "redis" {
		cc.redisHits++
		cc.misses--
	}
	if backendErr != nil {
		cc.redisErrors++
	}
	cc.running--
	delete(cc.pending, key)
	close(cc.changed)
	cc.changed = make(chan struct{})
	if e != nil {
		cc.failures++
	} else if generation == cc.generation {
		cc.keep(key, b)
		cc.store(name, b)
	}
	return b, hit, e
}

func validCachedImage(b []byte) bool {
	if len(b) < 12 || len(b) > redisImageLimit {
		return false
	}
	_, err := webp.DecodeConfig(bytes.NewReader(b))
	return err == nil && int(b[4])|int(b[5])<<8|int(b[6])<<16|int(b[7])<<24 == len(b)-8
}

// Expiry is based on generation time, independent of access frequency.
func (cc *imageCache) expire(now time.Time) {
	cc.lastSweep = now
	cutoff := now.Add(-30 * 24 * time.Hour).UnixNano()
	remaining := cc.files[:0]
	for _, f := range cc.files {
		if f.mtime >= cutoff {
			remaining = append(remaining, f)
			continue
		}
		if err := os.Remove(filepath.Join(cc.dir, f.name)); err != nil && !os.IsNotExist(err) {
			remaining = append(remaining, f)
			continue
		}
		cc.diskUsed -= f.size
		key := f.name[:len(f.name)-5]
		if el := cc.memory[key]; el != nil {
			cc.used -= len(cc.lru.Remove(el).(memoryImage).data)
			delete(cc.memory, key)
		}
	}
	cc.files = remaining
}

// Clear only files owned by this cache. In-flight renders may finish serving their
// caller, but cannot repopulate a cache cleared after they started.
func (cc *imageCache) clear() error {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.generation++
	cc.memory = make(map[string]*list.Element)
	cc.lru.Init()
	cc.used = 0
	remaining := cc.files[:0]
	var first error
	for _, f := range cc.files {
		if err := os.Remove(filepath.Join(cc.dir, f.name)); err != nil && !os.IsNotExist(err) {
			remaining = append(remaining, f)
			if first == nil {
				first = err
			}
		} else {
			cc.diskUsed -= f.size
		}
	}
	cc.files = remaining
	if cc.backend != nil {
		if err := cc.backend.Clear(context.Background()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (a api) cacheManagement(g *gin.RouterGroup) {
	g.GET("/cache", func(c *gin.Context) {
		cc := a.images
		cc.mu.Lock()
		defer cc.mu.Unlock()
		c.JSON(200, gin.H{"memory_bytes": cc.used, "memory_entries": len(cc.memory), "disk_bytes": cc.diskUsed, "disk_entries": len(cc.files), "running": cc.running, "memory_hits": cc.memoryHits, "disk_hits": cc.diskHits, "misses": cc.misses, "failures": cc.failures, "disk_available": cc.dir != ""})
	})
	g.POST("/cache/clear", func(c *gin.Context) {
		if !failed(c, a.images.clear()) {
			c.Status(204)
		}
	})
}

func (cc *imageCache) keep(key string, b []byte) {
	if len(b) > int(cc.settings.MemoryMb)<<20 {
		return
	}
	cc.trimMemory(len(b))
	cc.memory[key] = cc.lru.PushFront(memoryImage{key, b})
	cc.used += len(b)
}
