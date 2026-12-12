package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func unicodePath(raw, decoded string) []byte {
	b := []byte{10, 0, 1, 0, 0, 0x75, 0x70}
	b = binary.LittleEndian.AppendUint16(b, uint16(5+len(decoded)))
	b = append(b, 1)
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE([]byte(raw)))
	return append(b, decoded...)
}
func TestUnicodePath(t *testing.T) {
	raw := "\xc1\xf0\xc1\xa7\xb4\xa8/1.png"
	name := "琉璃川/1.png"
	valid := unicodePath(raw, name)
	for _, tc := range []struct {
		label string
		extra []byte
		flags uint16
		want  string
	}{
		{"valid", valid, 0, name}, {"flag", valid, 1 << 11, raw}, {"bad CRC", unicodePath("other", name), 0, raw}, {"short", valid[:10], 0, raw}, {"bad UTF8", unicodePath(raw, "\xff"), 0, raw}, {"empty", unicodePath(raw, ""), 0, raw}, {"absent", nil, 0, raw},
	} {
		f := &zip.File{FileHeader: zip.FileHeader{Name: raw, Extra: tc.extra, Flags: tc.flags}}
		if got := zipName(f); got != tc.want {
			t.Errorf("%s: %q", tc.label, got)
		}
	}
	valid[9] = 2
	if zipName(&zip.File{FileHeader: zip.FileHeader{Name: raw, Extra: valid}}) != raw {
		t.Fatal("unsupported version accepted")
	}
}
func TestBig5Name(t *testing.T) {
	raw := "\xa4\xe9\xb1\x60vol.01/\xa4\xe9\xb1\x60_01_001.jpg"
	f := &zip.File{FileHeader: zip.FileHeader{Name: raw}}
	const source = "[Comic][日常]Vol_01.zip"
	if got := zipImageName(f, source); got != "日常vol.01/日常_01_001.jpg" {
		t.Fatal(got)
	}
	if zipImageName(f, "other.zip") != raw {
		t.Fatal("ambiguous legacy name guessed")
	}
	f.Flags = 1 << 11
	if zipImageName(f, source) != raw {
		t.Fatal("UTF-8 flag ignored")
	}
	f.Flags = 0
	f.Extra = unicodePath(raw, "别名/1.jpg")
	if zipImageName(f, source) != "别名/1.jpg" {
		t.Fatal("Unicode path ignored")
	}
	f.Extra = nil
	f.Name = "../" + raw
	if got := zipImageName(f, source); got != "../日常vol.01/日常_01_001.jpg" {
		t.Fatal("traversal masked")
	}
}
func TestUnicodeScanAndCover(t *testing.T) {
	dir, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	raw := "\xc1\xf0\xc1\xa7\xb4\xa8/1.png"
	for _, tc := range []struct{ file, name string }{{"a.cbz", "琉璃川/1.png"}, {"b.zip", "../escape.png"}, {"c.zip", `C:\escape.png`}} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		entry, e := w.CreateHeader(&zip.FileHeader{Name: raw, NonUTF8: true, Extra: unicodePath(raw, tc.name)})
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(entry, image.NewGray(image.Rect(0, 0, 2, 3))); e != nil {
			t.Fatal(e)
		}
		if e = w.Close(); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, tc.file), b.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
	}
	items, e := Scan(ctx, dir)
	if e != nil || len(items) != 3 || items[0].Count != 1 || items[0].Entries[0] != "琉璃川/1.png" || items[1].Issue == "" || items[2].Issue == "" {
		t.Fatal(items, e)
	}
	if _, e = Cover(ctx, dir, "a.cbz", "ZIP", items[0].Entries[0]); e != nil {
		t.Fatal(e)
	}
}
