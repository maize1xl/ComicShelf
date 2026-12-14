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

// Digest uses the exact same framing and source stamps as the foreground scan.
func Digest(ctx context.Context, dir string, v Item) (string, error) {
	canonical, e := Canonical(dir)
	if e != nil || canonical != dir {
		return "", fs.ErrInvalid
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return "", e
	}
	defer root.Close()
	r := hashReader{}
	h := sha256.New()
	if v.Format == "IMAGES" {
		stamps := map[string]string{}
		for _, name := range v.Entries {
			p := path.Join(v.Path, name)
			info, e := root.Lstat(filepath.FromSlash(p))
			if e != nil || !info.Mode().IsRegular() {
				return "", fs.ErrInvalid
			}
			stamps[p] = stamp(info)
			fmt.Fprintf(h, "%d:%s:%s;", len(name), name, stamps[p])
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != v.Stamp {
			return "", fs.ErrInvalid
		}
		e = r.folderHash(ctx, root, &v, stamps)
		return v.Digest, e
	}
	f, e := root.Open(filepath.FromSlash(v.Path))
	if e != nil {
		return "", e
	}
	defer f.Close()
	if e = r.hashFile(ctx, f, h, v.Stamp); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func stamp(info fs.FileInfo) string {
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
}

// One buffer per serial scan, shared by all files including image folders.
type hashReader struct {
	buf   [128 << 10]byte
	store BatchStore
}

func (r *hashReader) hashFile(ctx context.Context, f *os.File, h hash.Hash, expected string) error {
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
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, e := f.Read(r.buf[:])
		if o, ok := ctx.Value(batchOptionsKey{}).(BatchOptions); ok && n > 0 && o.Throttle != nil {
			if err := o.Throttle(ctx, n); err != nil {
				return err
			}
		}
		h.Write(r.buf[:n])
		if n > 0 && r.store != nil {
			r.store.ReadBytes(n)
		}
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
func (r *hashReader) folderHash(ctx context.Context, root *os.Root, v *Item, stamps map[string]string) error {
	h := sha256.New()
	for _, name := range v.Entries {
		p := path.Join(v.Path, name)
		f, e := root.Open(filepath.FromSlash(p))
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%d:%s", len(name), name)
		e = r.hashFile(ctx, f, h, stamps[p])
		f.Close()
		if e != nil {
			return e
		}
	}
	v.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return nil
}
