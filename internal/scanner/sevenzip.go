package scanner

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/bodgit/sevenzip"
	"github.com/ulikunitz/xz/lzma"
)

var errSevenLimit = errors.New("7Z加密、算法不支持或超过解码预算")

type sevenCloser struct {
	io.Reader
	io.Closer
}
type sevenInput struct {
	context.Context
	io.ReaderAt
	left int64
}

func (r *sevenInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.left {
		return 0, errSevenLimit
	}
	r.left -= int64(len(p))
	return r.ReaderAt.ReadAt(p, off)
}

func init() {
	reject := func([]byte, uint64, []io.ReadCloser) (io.ReadCloser, error) { return nil, errSevenLimit }
	// Image archives need only Copy/LZMA/LZMA2. Reject encryption and uncommon
	// codecs rather than accepting their unbounded dictionary requirements.
	for _, id := range [][]byte{{3}, {3, 3, 1, 3}, {3, 3, 1, 0x1b}, {3, 3, 2, 5}, {3, 3, 4, 1}, {3, 3, 5, 1}, {3, 3, 7, 1}, {3, 3, 8, 5}, {4, 1, 8}, {4, 2, 2}, {4, 0xf7, 0x11, 1}, {4, 0xf7, 0x11, 2}, {4, 0xf7, 0x11, 4}, {6, 0xf1, 7, 1}, {0x0a}, {3, 4, 1}} {
		sevenzip.RegisterDecompressor(id, reject)
	}
	sevenzip.RegisterDecompressor([]byte{0}, func(_ []byte, size uint64, rs []io.ReadCloser) (io.ReadCloser, error) {
		if len(rs) != 1 || size > 256<<20 {
			return nil, errSevenLimit
		}
		return rs[0], nil
	})
	sevenzip.RegisterDecompressor([]byte{3, 1, 1}, func(p []byte, size uint64, rs []io.ReadCloser) (io.ReadCloser, error) {
		if len(rs) != 1 || len(p) != 5 || binary.LittleEndian.Uint32(p[1:]) > 64<<20 || size > 256<<20 {
			return nil, errSevenLimit
		}
		header := append([]byte(nil), p...)
		header = binary.LittleEndian.AppendUint64(header, size)
		r, err := lzma.NewReader(io.MultiReader(bytes.NewReader(header), rs[0]))
		if err != nil {
			return nil, err
		}
		return &sevenCloser{r, rs[0]}, nil
	})
	sevenzip.RegisterDecompressor([]byte{0x21}, func(p []byte, size uint64, rs []io.ReadCloser) (io.ReadCloser, error) {
		if len(rs) != 1 || len(p) != 1 || p[0] > 28 || size > 256<<20 {
			return nil, errSevenLimit
		}
		cfg := lzma.Reader2Config{DictCap: (2 | (int(p[0]) & 1)) << (p[0]/2 + 11)}
		r, err := cfg.NewReader2(rs[0])
		if err != nil {
			return nil, err
		}
		return &sevenCloser{r, rs[0]}, nil
	})
}

func openSeven(ctx context.Context, input io.ReaderAt, size int64) (*sevenzip.Reader, error) {
	var h [32]byte
	if _, err := input.ReadAt(h[:], 0); err != nil {
		return nil, err
	}
	if string(h[:6]) != "7z\xbc\xaf\x27\x1c" {
		return nil, fs.ErrInvalid
	}
	offset, length := binary.LittleEndian.Uint64(h[12:20]), binary.LittleEndian.Uint64(h[20:28])
	if size < 32 || length > 16<<20 || offset > uint64(size-32) || length > uint64(size-32)-offset {
		return nil, errSevenLimit
	}
	z, err := sevenzip.NewReader(&sevenInput{ctx, input, 384 << 20}, size)
	if err != nil {
		return nil, err
	}
	if len(z.File) > 100000 {
		return nil, errSevenLimit
	}
	streams := map[int]uint64{}
	names := map[string]bool{}
	budget := 16 << 20
	for _, f := range z.File {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() || !fs.ValidPath(name) || strings.ContainsAny(name, ":\x00") || names[name] {
			return nil, fs.ErrInvalid
		}
		names[name] = true
		budget -= len(name) + 32
		if budget < 0 || f.UncompressedSize > 256<<20 || streams[f.Stream] > (256<<20)-f.UncompressedSize {
			return nil, errSevenLimit
		}
		streams[f.Stream] += f.UncompressedSize
	}
	return z, nil
}
