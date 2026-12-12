package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestEPUB(t *testing.T) {
	d, e := Canonical(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for _, ver := range []string{"2.0", "3.0"} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for n, s := range map[string]string{"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OPS/content.opf"/></rootfiles></container>`, "OPS/content.opf": `<package version="` + ver + `"><metadata><title>书名</title><creator>作者</creator></metadata><manifest><item id="a" href="body/page.xhtml"/></manifest><spine><itemref idref="a"/></spine></package>`, "OPS/body/page.xhtml": `<html><head><title>忽略</title></head><body><script>bad</script><p>正文</p><img src="https://invalid/test.png"/><img src="../cover.png"/></body></html>`} {
			f, _ := w.Create(n)
			f.Write([]byte(s))
		}
		f, _ := w.Create("OPS/cover.png")
		png.Encode(f, image.NewGray(image.Rect(0, 0, 16, 24)))
		w.Close()
		z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		var m Metadata
		parts := spine(z, &m)
		if len(parts) != 1 || m.Author != "作者" {
			t.Fatal(m, parts)
		}
		text, imgs, e := epubPart(z, parts[0])
		if e != nil || text != "正文" || len(imgs) != 1 {
			t.Fatal(text, imgs, e)
		}
		p := ver + ".epub"
		os.WriteFile(filepath.Join(d, p), b.Bytes(), 0600)
		if _, e := Cover(context.Background(), d, p, "EPUB", parts[0]); e != nil {
			t.Fatal(e)
		}
	}
}
