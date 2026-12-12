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
)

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
