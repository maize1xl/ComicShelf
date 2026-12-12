package main

import (
	"bytes"
	"comicshelf/internal/db"
	"comicshelf/internal/scanner"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheExpiry(t *testing.T) {
	cc := newImageCache(t.TempDir())
	cc.settings = db.SettingsRow{MemoryMb: 1, DiskGb: 1}
	key := strings.Repeat("c", 64)
	cc.store(key+".webp", []byte("cache"))
	cc.keep(key, []byte("cache"))
	cc.files[0].mtime = time.Now().Add(-31 * 24 * time.Hour).UnixNano()
	cc.expire(time.Now())
	if cc.diskUsed != 0 || cc.used != 0 || len(cc.files) != 0 {
		t.Fatal("expiry accounting")
	}
	if _, err := os.Stat(filepath.Join(cc.dir, key+".webp")); !os.IsNotExist(err) {
		t.Fatal("expired file retained", err)
	}
}

func TestCacheClearDuringRender(t *testing.T) {
	cc := newImageCache(t.TempDir())
	s := db.SettingsRow{Revision: 1, MemoryMb: 1, DiskGb: 1, Workers: 1}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _, err := cc.get(t.Context(), strings.Repeat("b", 64), s, func() ([]byte, error) {
			close(started)
			<-release
			return []byte("rendered"), nil
		})
		if err != nil {
			t.Error(err)
		}
	}()
	<-started
	if err := cc.clear(); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	if cc.used != 0 || cc.diskUsed != 0 || cc.running != 0 {
		t.Fatal("render repopulated cleared cache")
	}
	if err := os.WriteFile(filepath.Join(cc.dir, "unrelated.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cc.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cc.dir, "unrelated.txt")); err != nil {
		t.Fatal("deleted unrelated file", err)
	}
}

func TestImageCache(t *testing.T) {
	dir := t.TempDir()
	src := t.TempDir()
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 32, 48))); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(src, "p.png"), buf.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	src, e := scanner.Canonical(src)
	if e != nil {
		t.Fatal(e)
	}
	s := db.SettingsRow{Revision: 1, MemoryMb: 1, DiskGb: 1, Workers: 2, AutoClean: true}
	key := strings.Repeat("a", 64)
	cc := newImageCache(dir)
	ctx := t.Context()
	var calls atomic.Int32
	load := func() ([]byte, error) { calls.Add(1); return scanner.Cover(ctx, src, ".", "IMAGES", "p.png") }
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, e := cc.get(ctx, key, s, load); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	cc = newImageCache(dir)
	if _, hit, e := cc.get(ctx, key, s, load); e != nil || hit != "disk" || calls.Load() != 1 {
		t.Fatal(hit, e, calls.Load())
	}
	cc.settings.AutoClean = false
	if cc.room(1 << 30) {
		t.Fatal("over budget")
	}
	cc.settings.AutoClean = true
	if !cc.room(1<<30) || cc.diskUsed != 0 {
		t.Fatal("eviction")
	}
	s.Revision++
	s.MemoryMb = 0
	s.DiskGb = 0
	if _, hit, e := cc.get(ctx, key, s, load); e != nil || hit != "miss" || cc.used != 0 || cc.diskUsed != 0 {
		t.Fatal(hit, e)
	}
}
