package scanner

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/image/bmp"
	"golang.org/x/image/webp"
)

const maxCoverBytes = 96 << 20

var largeSlot = make(chan struct{}, 1)

type Spec struct{ Width, Height, Quality int }

var ErrCoverLimit = errors.New("cover exceeds image budget")

// Cover reads a single previously indexed entry without extracting an archive to disk.
func Cover(ctx context.Context, dir, source, format, entry string) ([]byte, error) {
	return Render(ctx, dir, source, format, entry, Spec{360, 540, 85})
}

func Render(ctx context.Context, dir, source, format, entry string, spec Spec) ([]byte, error) {
	return RenderWithEncoding(ctx, dir, source, format, entry, spec, "")
}
func RenderWithEncoding(ctx context.Context, dir, source, format, entry string, spec Spec, hint string) ([]byte, error) {
	if spec.Width < 1 || spec.Width > 4096 || spec.Height < 1 || spec.Height > 8192 || spec.Quality < 1 || spec.Quality > 100 {
		return nil, fs.ErrInvalid
	}
	thumbnail := spec.thumbnail
	if !fs.ValidPath(source) || !fs.ValidPath(entry) || (format != "PDF" && format != "EPUB" && !imageFile(entry)) || strings.ContainsAny(source+entry, "\\:\x00") {
		return nil, fs.ErrInvalid
	}
	canonical, err := Canonical(dir)
	if err != nil || canonical != dir {
		return nil, fs.ErrPermission
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if format == "IMAGES" {
		if path.Base(entry) != entry {
			return nil, fs.ErrInvalid
		}
		source = path.Join(source, entry)
	}
	file := filepath.FromSlash(source)
	meta, err := root.Lstat(file)
	if err != nil || !meta.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	f, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(meta, info) {
		return nil, fs.ErrInvalid
	}
	switch format {
	case "IMAGES":
		return thumbnail(ctx, f, info.Size())
	case "PDF":
		n, e := strconv.Atoi(entry)
		if e != nil || n < 1 {
			return nil, fs.ErrInvalid
		}
		if info.Size() > 256<<20 {
			return nil, ErrCoverLimit
		}
		return spec.worker(ctx, io.LimitReader(f, info.Size()+1), info.Size(), "pdf.cjs", entry)
	case "EPUB":
		z, e := zip.NewReader(f, info.Size())
		if e != nil {
			return nil, e
		}
		_, images, e := epubPart(z, entry)
		if e != nil || len(images) == 0 {
			return nil, fs.ErrNotExist
		}
		for _, member := range z.File {
			if member.Name == images[0] && member.Mode().IsRegular() {
				r, e := member.Open()
				if e != nil {
					return nil, e
				}
				defer r.Close()
				return thumbnail(ctx, r, int64(member.UncompressedSize64))
			}
		}
		return nil, fs.ErrNotExist
	case "ZIP":
		z, err := zip.NewReader(f, info.Size())
		if err != nil {
			return nil, err
		}
		for _, member := range z.File {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if strings.ReplaceAll(resolved(member, source, hint), "\\", "/") != entry || !member.Mode().IsRegular() || member.UncompressedSize64 == 0 {
				continue
			}
			if member.UncompressedSize64 > maxCoverBytes || member.CompressedSize64 > maxCoverBytes {
				return nil, ErrCoverLimit
			}
			r, err := member.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return thumbnail(ctx, r, int64(member.UncompressedSize64))
		}
	case "7Z":
		z, err := openSeven(ctx, f, info.Size())
		if err != nil {
			return nil, err
		}
		for _, member := range z.File {
			if strings.ReplaceAll(member.Name, "\\", "/") != entry || !member.Mode().IsRegular() {
				continue
			}
			if member.UncompressedSize > maxCoverBytes {
				return nil, ErrCoverLimit
			}
			r, err := member.Open()
			if err != nil {
				return nil, err
			}
			defer r.Close()
			return thumbnail(ctx, r, int64(member.UncompressedSize))
		}
	case "RAR4", "RAR5":
		r, err := rardecode.NewReader(f, rardecode.MaxDictionarySize(32<<20))
		if err != nil {
			return nil, err
		}
		for i := 0; i < 100000; i++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			h, err := r.Next()
			if err != nil {
				return nil, err
			}
			if h.Solid || h.Encrypted || h.HeaderEncrypted {
				return nil, fs.ErrInvalid
			}
			if strings.ReplaceAll(h.Name, "\\", "/") == entry && h.Mode().IsRegular() && h.UnPackedSize > 0 {
				return thumbnail(ctx, r, h.UnPackedSize)
			}
		}
	}
	return nil, fs.ErrNotExist
}

// Thumbnail validates and normalizes uploaded artwork without touching sources.
func (s Spec) Thumbnail(ctx context.Context, r io.Reader, size int64) ([]byte, error) {
	return s.thumbnail(ctx, r, size)
}

func (s Spec) thumbnail(ctx context.Context, r io.Reader, size int64) ([]byte, error) {
	if size < 1 || size > maxCoverBytes {
		return nil, ErrCoverLimit
	}
	// Reject unknown formats before handing any bytes to native loaders.
	var head bytes.Buffer
	input := io.LimitReader(r, size+1)
	prefix := make([]byte, min(size, 256))
	if _, err := io.ReadFull(input, prefix); err != nil {
		return nil, err
	}
	input = io.LimitReader(io.MultiReader(bytes.NewReader(prefix), input), size+1)
	cfg, format, err := image.DecodeConfig(io.TeeReader(io.LimitReader(input, 2<<20), &head))
	if err != nil {
		// AVIF metadata is checked by the bounded native worker before decoding.
		if !avifHeader(prefix) {
			return nil, err
		}
		select {
		case largeSlot <- struct{}{}:
			defer func() { <-largeSlot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return s.worker(ctx, io.MultiReader(&head, input), size, "render.cjs", "")
	}
	if format == "bmp" {
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32768 || cfg.Height > 32768 || int64(cfg.Width)*int64(cfg.Height) > 40000000 {
			return nil, ErrCoverLimit
		}
		select {
		case largeSlot <- struct{}{}:
			defer func() { <-largeSlot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		img, e := bmp.Decode(io.MultiReader(&head, input))
		if e != nil {
			return nil, e
		}
		var normalized bytes.Buffer
		if e := png.Encode(&normalized, img); e != nil {
			return nil, e
		}
		if normalized.Len() > maxCoverBytes {
			return nil, ErrCoverLimit
		}
		return s.worker(ctx, &normalized, int64(normalized.Len()), "render.cjs", "")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32768 || cfg.Height > 32768 || int64(cfg.Width)*int64(cfg.Height) > 260000000 {
		return nil, ErrCoverLimit
	}
	if int64(cfg.Width)*int64(cfg.Height) > 40000000 {
		select {
		case largeSlot <- struct{}{}:
			defer func() { <-largeSlot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.worker(ctx, io.MultiReader(&head, input), size, "render.cjs", "")
}
func avifHeader(b []byte) bool {
	if len(b) < 16 || string(b[4:8]) != "ftyp" {
		return false
	}
	n := int(binary.BigEndian.Uint32(b[:4]))
	if n < 16 || n > len(b) || n%4 != 0 {
		return false
	}
	for i := 8; i+4 <= n; i += 4 {
		if i == 12 {
			continue
		}
		if string(b[i:i+4]) == "avif" || string(b[i:i+4]) == "avis" {
			return true
		}
	}
	return false
}

func (s Spec) worker(ctx context.Context, input io.Reader, size int64, program, page string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	script := filepath.Join("cmd", "media", program)
	if _, err := os.Stat(script); err != nil {
		script = filepath.Join("..", "..", script)
	}
	cmd := exec.CommandContext(ctx, "node", "--max-old-space-size=384", script, strconv.Itoa(s.Width), strconv.Itoa(s.Height), strconv.Itoa(s.Quality), strconv.FormatInt(size, 10), page)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir()}
	cmd.Stdin = input
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 42 {
			return nil, ErrCoverLimit
		}
		return nil, err
	}
	result, err := webp.DecodeConfig(bytes.NewReader(out))
	if err != nil || result.Width > s.Width || result.Height > s.Height {
		return nil, fs.ErrInvalid
	}
	return out, nil
}
