package scanner

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

func stamp(info fs.FileInfo) string {
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
}
func hashFile(ctx context.Context, f *os.File, h hash.Hash, expected string) error {
	before, e := f.Stat()
	if e != nil {
		return e
	}
	if !before.Mode().IsRegular() || stamp(before) != expected {
		return fs.ErrInvalid
	}
	if _, e = f.Seek(0, 0); e != nil {
		return e
	}
	fmt.Fprintf(h, "%d:", before.Size())
	buf := make([]byte, 128<<10)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, e := f.Read(buf)
		h.Write(buf[:n])
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	after, e := f.Stat()
	if e != nil {
		return e
	}
	if stamp(after) != expected {
		return fs.ErrInvalid
	}
	return nil
}
func folderHash(ctx context.Context, root *os.Root, v *Item, stamps map[string]string) error {
	h := sha256.New()
	for _, name := range v.Entries {
		p := path.Join(v.Path, name)
		f, e := root.Open(filepath.FromSlash(p))
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%d:%s", len(name), name)
		e = hashFile(ctx, f, h, stamps[p])
		f.Close()
		if e != nil {
			return e
		}
	}
	v.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return nil
}
