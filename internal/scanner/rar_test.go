package scanner

import (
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

// Generate a RAR5 stored file, without a proprietary archiver.
func TestStoredCBR(t *testing.T) {
	d, e := Canonical(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var pic bytes.Buffer
	png.Encode(&pic, image.NewGray(image.Rect(0, 0, 12, 20)))
	var b bytes.Buffer
	b.WriteString("Rar!\x1a\x07\x01\x00")
	block := func(data []byte) {
		h := binary.AppendUvarint(nil, uint64(len(data)))
		h = append(h, data...)
		binary.Write(&b, binary.LittleEndian, crc32.ChecksumIEEE(h))
		b.Write(h)
	}
	block([]byte{1, 0, 0})
	size := uint64(pic.Len())
	h := binary.AppendUvarint([]byte{2, 2}, size)
	h = binary.AppendUvarint(append(h, 4), size)
	h = append(h, 32)
	h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(pic.Bytes()))
	h = append(h, 0, 0, 5)
	block(append(h, "1.png"...))
	b.Write(pic.Bytes())
	block([]byte{5, 0, 0})
	if e = os.WriteFile(filepath.Join(d, "卷.cbr"), b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	v, e := Scan(context.Background(), d)
	if e != nil || len(v) != 1 || v[0].Format != "RAR5" || v[0].Count != 1 {
		t.Fatal(v, e)
	}
	if _, e = Cover(context.Background(), d, "卷.cbr", "RAR5", "1.png"); e != nil {
		t.Fatal(e)
	}
}
