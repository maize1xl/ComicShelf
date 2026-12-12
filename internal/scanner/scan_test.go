package scanner

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestScan(t *testing.T) {
	dir := t.TempDir()
	pack := func(name string, files map[string]string) {
		f, e := os.Create(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		z := zip.NewWriter(f)
		for p, v := range files {
			w, e := z.Create(p)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write([]byte(v)); e != nil {
				t.Fatal(e)
			}
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	pack("卷2.cbz", map[string]string{"第10話/1.jpg": "a", "第2話/10.png": "b", "第2話/2.webp": "c", "__MACOSX/a.jpg": "skip"})
	pack("卷10.epub", map[string]string{"META-INF/container.xml": `<container><rootfiles><rootfile full-path="x/book.opf"/></rootfiles></container>`, "x/book.opf": `<package><manifest><item id="a" href="a.xhtml"/><item id="b" href="b.xhtml"/></manifest><spine><itemref idref="b"/><itemref idref="a"/></spine></package>`, "x/a.xhtml": "a", "x/b.xhtml": "b"})
	pack("坏.zip", map[string]string{"../outside.jpg": "x"})
	for _, n := range []string{"1.JPG", "3.gif", "invalid.pdf", "x.flac", "a.jpg.part"} {
		if e := os.WriteFile(filepath.Join(dir, n), []byte("file"), 0444); e != nil {
			t.Fatal(e)
		}
	}
	items, e := Scan(context.Background(), dir)
	if e != nil || len(items) != 5 {
		t.Fatal(items, e)
	}
	m := map[string]Item{}
	for _, v := range items {
		m[v.Path] = v
	}
	if !slices.Equal(m["卷2.cbz"].Entries, []string{"第2話/2.webp", "第2話/10.png", "第10話/1.jpg"}) || !slices.Equal(m["卷10.epub"].Entries, []string{"x/b.xhtml", "x/a.xhtml"}) || m["."].Count != 2 || m["坏.zip"].Issue == "" || m["invalid.pdf"].Issue == "" {
		t.Fatal(items)
	}
}
