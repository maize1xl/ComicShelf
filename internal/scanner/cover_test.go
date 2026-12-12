package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"golang.org/x/image/bmp"
	"golang.org/x/image/webp"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExtendedImages(t *testing.T) {
	dir, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := bmp.Encode(&b, image.NewRGBA(image.Rect(0, 0, 80, 120))); err != nil {
		t.Fatal(err)
	}
	avif := exec.CommandContext(t.Context(), "node", "-e", "require('./cmd/media/node_modules/sharp')({create:{width:80,height:120,channels:3,background:'white'}}).avif().toBuffer().then(b=>process.stdout.write(b))")
	avif.Dir = "../.."
	a, err := avif.Output()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"第1页.bmp": b.Bytes(), "第2页.avif": a} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		out, err := Cover(t.Context(), dir, ".", "IMAGES", name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cfg, err := webp.DecodeConfig(bytes.NewReader(out))
		if err != nil || cfg.Width != 80 || cfg.Height != 120 {
			t.Fatal(cfg, err)
		}
		after, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(after, data) {
			t.Fatal("source changed", err)
		}
	}
	items, err := Scan(t.Context(), dir)
	if err != nil || len(items) != 1 || items[0].Count != 2 {
		t.Fatal(items, err)
	}
}

func TestCover(t *testing.T) {
	dir, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var b bytes.Buffer
	if err = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 800, 1200))); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dir, "首图.png")
	if err = os.WriteFile(original, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(original)
	var z bytes.Buffer
	out := zip.NewWriter(&z)
	member, err := out.Create("第2話/首图.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = member.Write(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "测试.cbz"), z.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, v := range [][3]string{{".", "IMAGES", "首图.png"}, {"测试.cbz", "ZIP", "第2話/首图.png"}} {
		thumb, e := Cover(ctx, dir, v[0], v[1], v[2])
		if e != nil {
			t.Fatal(e)
		}
		cfg, e := webp.DecodeConfig(bytes.NewReader(thumb))
		if e != nil || cfg.Width != 360 || cfg.Height != 540 {
			t.Fatal(cfg, e)
		}
	}
	after, _ := os.Stat(original)
	data, _ := os.ReadFile(original)
	if !bytes.Equal(data, b.Bytes()) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("source changed")
	}
	if _, e := Cover(ctx, dir, ".", "IMAGES", "../首图.png"); e == nil {
		t.Fatal("unsafe entry")
	}
	if _, e := (Spec{}).thumbnail(ctx, nil, maxCoverBytes+1); !errors.Is(e, ErrCoverLimit) {
		t.Fatal("missing limit")
	}
}
