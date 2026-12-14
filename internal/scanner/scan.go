// Package scanner indexes media without writing to the source tree.
package scanner

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
	"github.com/nwaples/rardecode/v2"
)

type Item struct {
	Stamp, Digest, Encoding string
	Embedded                Metadata
	Reused                  bool
	Path                    string   `json:"path"`
	Format                  string   `json:"format"`
	Count                   int      `json:"count"`
	Entries                 []string `json:"entries"`
	Issue                   string   `json:"issue"`
}

func digit(b byte) bool { return b >= '0' && b <= '9' }
func Natural(a, b string) int {
	x, y := strings.ToLower(a), strings.ToLower(b)
	for len(x) > 0 && len(y) > 0 {
		if digit(x[0]) && digit(y[0]) {
			i, j := 1, 1
			for i < len(x) && digit(x[i]) {
				i++
			}
			for j < len(y) && digit(y[j]) {
				j++
			}
			p, q := strings.TrimLeft(x[:i], "0"), strings.TrimLeft(y[:j], "0")
			if len(p) != len(q) {
				return len(p) - len(q)
			}
			if p != q {
				return strings.Compare(p, q)
			}
			x, y = x[i:], y[j:]
			continue
		}
		if x[0] != y[0] {
			if x[0] == '/' {
				return -1
			}
			if y[0] == '/' {
				return 1
			}
			return int(x[0]) - int(y[0])
		}
		x, y = x[1:], y[1:]
	}
	if len(x) != len(y) {
		return len(x) - len(y)
	}
	return strings.Compare(a, b)
}
func imageFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bmp":
		return true
	}
	return false
}

// WatchFile uses the same input types as the indexer.
func WatchFile(name string) bool {
	if imageFile(name) {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".cbz", ".cbr", ".rar", ".pdf", ".epub", ".7z", ".cb7":
		return true
	}
	return false
}

func IgnoreName(name string) bool { return ignore(name) }

func ignore(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, ".") || n == "__macosx" || n == "@eadir" || n == "#recycle" || n == "$recycle.bin" || n == "system volume information"
}
func Canonical(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fs.ErrInvalid
	}
	p, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		return "", err
	}
	if filepath.Dir(p) == p {
		return "", fs.ErrInvalid
	}
	f, err := os.OpenRoot(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return p, nil
}
func Scan(ctx context.Context, dir string) ([]Item, error) { return Index(ctx, dir, nil, false) }
func Index(ctx context.Context, dir string, prior map[string]Item, hashing bool) ([]Item, error) {
	return index(ctx, dir, prior, hashing, nil, nil)
}

// BatchStore persists complete batches independently of the published shelf.
type BatchStore interface {
	Load(context.Context, []string) (map[string]Item, error)
	Save(context.Context, []Item) error
	ReadBytes(int)
}

type BatchOptions struct {
	Quick, Deep bool
	Count       int
	Bytes       int64
	Volume      func(int64, int64)
	Throttle    func(context.Context, int) error
	Verified    func()
}
type batchOptionsKey struct{}

func WithBatchOptions(ctx context.Context, o BatchOptions) context.Context {
	return context.WithValue(ctx, batchOptionsKey{}, o)
}
func IndexBatches(ctx context.Context, dir string, store BatchStore, report func(files, sources, total int)) error {
	_, err := index(ctx, dir, nil, true, store, report)
	return err
}

func index(ctx context.Context, dir string, prior map[string]Item, hashing bool, store BatchStore, report func(files, sources, total int)) ([]Item, error) {
	// Collect candidates during the existing walk so the denominator needs no second NAS traversal.
	type candidate struct {
		path, sig string
		size      int64
	}
	var pending []candidate
	files, total := 0, 0
	stamps := map[string]string{}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	before, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	var items []Item
	folders := map[string][]string{}
	folderBytes := map[string]int64{}
	budget := 128 << 20
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != "." && ignore(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if !utf8.ValidString(p) {
			return fs.ErrInvalid
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() == 0 || !info.Mode().IsRegular() {
			return nil
		}
		files++
		if report != nil {
			report(files, len(items), total)
		}
		budget -= len(p) + 128
		if budget < 0 {
			return errors.New("index too large")
		}
		if imageFile(p) {
			stamps[p] = stamp(info)
			parent := path.Dir(p)
			folderBytes[parent] += info.Size()
			folders[parent] = append(folders[parent], path.Base(p))
			return nil
		}
		if !WatchFile(p) {
			return nil
		}
		pending = append(pending, candidate{p, stamp(info), info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	after, err := os.Stat(dir)
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.New("root changed")
	}
	total = len(pending) + len(folders)
	if report != nil {
		report(files, 0, total)
	}
	o, _ := ctx.Value(batchOptionsKey{}).(BatchOptions)
	if o.Count < 1 {
		o.Count = 32
	}
	if o.Bytes < 1 {
		o.Bytes = 1 << 30
	}
	if o.Quick {
		hashing = false
	}
	reader := hashReader{store: store}
	parse := func(c candidate) error {
		p, sig := c.path, c.sig
		old := prior[p]
		item := old
		if !o.Deep && old.Stamp == sig && (old.Digest != "" || o.Quick) && old.Issue == "" {
			item.Reused = true
		} else {
			f, err := root.Open(filepath.FromSlash(p))
			if err != nil {
				return err
			}
			defer f.Close()
			item = inspect(ctx, f, p, c.size, old.Encoding)
			item.Encoding = old.Encoding
			item.Stamp = sig
			if hashing {
				h := sha256.New()
				if e := reader.hashFile(ctx, f, h, sig); e != nil {
					return e
				}
				item.Digest = fmt.Sprintf("%x", h.Sum(nil))
			}
		}
		for _, s := range item.Entries {
			budget -= len(s) + 32
		}
		if budget < 0 {
			return errors.New("index too large")
		}
		items = append(items, item)
		return nil
	}
	parseFolder := func(p string, names []string) error {
		slices.SortStableFunc(names, Natural)
		v := Item{Path: p, Format: "IMAGES", Entries: names, Count: len(names)}
		h := sha256.New()
		for _, n := range names {
			fmt.Fprintf(h, "%d:%s:%s;", len(n), n, stamps[path.Join(p, n)])
		}
		v.Stamp = fmt.Sprintf("%x", h.Sum(nil))
		if old := prior[p]; !o.Deep && old.Stamp == v.Stamp && (old.Digest != "" || o.Quick) {
			v.Digest = old.Digest
			v.Reused = true
		} else if hashing {
			if err := reader.folderHash(ctx, root, &v, stamps); err != nil {
				return err
			}
		}
		if v.Count == 1 {
			v.Issue = "单张图片，待复核"
		}
		items = append(items, v)
		return nil
	}
	for p, size := range folderBytes {
		pending = append(pending, candidate{path: p, size: size})
	}
	var volume, processed int64
	for _, v := range pending {
		volume += v.size
	}
	if o.Volume != nil {
		o.Volume(volume, 0)
	}
	// Keep result metadata bounded per batch. A single large source stays intact.
	for first := 0; first < total; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		paths := make([]string, 0, 32)
		var size int64
		for _, c := range pending[first:] {
			if len(paths) == o.Count || len(paths) > 0 && c.size > o.Bytes-size {
				break
			}
			paths = append(paths, c.path)
			size += c.size
		}
		if store != nil {
			prior, err = store.Load(ctx, paths)
			if err != nil {
				return nil, err
			}
			budget = 128 << 20
		}
		for i, p := range paths {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if names, ok := folders[p]; ok {
				err = parseFolder(p, names)
			} else {
				err = parse(pending[first+i])
			}
			if err != nil {
				return nil, err
			}
			v := &items[len(items)-1]
			if o.Deep && v.Issue == "" {
				for page := 0; page < v.Count; page++ {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					var issue error
					if v.Format == "EPUB" {
						_, issue = ReadDocument(dir, v.Path, v.Entries[page])
					} else {
						entry := fmt.Sprint(page + 1)
						if v.Format != "PDF" {
							entry = v.Entries[page]
						}
						_, issue = RenderWithEncoding(ctx, dir, v.Path, v.Format, entry, Spec{360, 540, 85}, v.Encoding)
					}
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					if issue != nil {
						v.Issue = fmt.Sprintf("第 %d 页读取或渲染失败，请复核文件和渲染环境", page+1)
						break
					}
					if o.Verified != nil {
						o.Verified()
					}
				}
			}
			processed += pending[first+i].size
			if o.Volume != nil {
				o.Volume(volume, processed)
			}
			if report != nil {
				report(files, first+i+1, total)
			}
		}
		if store != nil {
			if err := store.Save(ctx, items); err != nil {
				return nil, err
			}
			items = nil
			prior = nil
		}
		first += len(paths)
	}
	if after, e := os.Stat(dir); e != nil || !os.SameFile(before, after) {
		return nil, errors.New("root changed during hashing")
	}
	slices.SortStableFunc(items, func(a, b Item) int { return Natural(a.Path, b.Path) })
	return items, ctx.Err()
}
func inspect(ctx context.Context, f *os.File, p string, size int64, hint string) (v Item) {
	v = Item{Path: p, Format: "UNKNOWN", Issue: "无法识别或文件损坏"}
	defer func() {
		if recover() != nil {
			v.Issue = "解析失败"
			v.Entries = nil
			v.Count = 0
		}
	}()
	var header [8]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return
	}
	sig := string(header[:])
	bytesLeft := 16 << 20
	add := func(name string) bool {
		name = strings.ReplaceAll(name, "\\", "/")
		if !imageFile(name) {
			return true
		}
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\x00:") {
			v.Issue = "包内路径或编码异常"
			return false
		}
		for _, part := range strings.Split(name, "/") {
			if ignore(part) {
				return true
			}
		}
		bytesLeft -= len(name) + 32
		if bytesLeft < 0 {
			v.Issue = "条目清单超限"
			return false
		}
		v.Entries = append(v.Entries, name)
		return true
	}
	switch {
	case strings.HasPrefix(sig, "%PDF-"):
		v.Format = "PDF"
		r, e := pdf.NewReader(f, size)
		if e != nil {
			return
		}
		v.Count = r.NumPage()
		if v.Count > 0 {
			v.Issue = ""
		}
		return
	case strings.HasPrefix(sig, "PK\x03\x04"):
		v.Format = "ZIP"
		z, e := zip.NewReader(f, size)
		if e != nil {
			return
		}
		if len(z.File) > 100000 {
			v.Issue = "压缩包条目过多"
			return
		}
		if slices.ContainsFunc(z.File, func(x *zip.File) bool { return x.Name == "META-INF/container.xml" }) || strings.EqualFold(path.Ext(p), ".epub") {
			v.Format = "EPUB"
			v.Entries = spine(z, &v.Embedded)
			if len(v.Entries) > 0 {
				v.Issue = ""
			}
			return
		}
		v.Embedded = comicInfo(z)
		for _, entry := range z.File {
			if ctx.Err() != nil {
				return
			}
			if entry.Flags&1 != 0 {
				v.Issue = "加密压缩包"
				return
			}
			if entry.Mode().IsRegular() && entry.UncompressedSize64 > 0 && !add(resolved(entry, p, hint)) {
				return
			}
		}
	case strings.HasPrefix(sig, "7z\xbc\xaf\x27\x1c"):
		v.Format = "7Z"
		z, err := openSeven(ctx, f, size)
		if err != nil {
			v.Issue = "7Z损坏、加密、算法不支持或超过预算"
			return
		}
		checked := map[int]bool{}
		for _, member := range z.File {
			if !member.Mode().IsRegular() || member.UncompressedSize == 0 {
				continue
			}
			if !checked[member.Stream] {
				r, e := member.Open()
				if e != nil {
					v.Issue = "7Z加密、算法不支持或超过预算"
					v.Entries = nil
					return
				}
				var b [1]byte
				_, e = io.ReadFull(r, b[:])
				r.Close()
				if e != nil {
					v.Issue = "7Z内容损坏或不可解码"
					v.Entries = nil
					return
				}
				checked[member.Stream] = true
			}
			if !add(member.Name) {
				return
			}
		}
	case strings.HasPrefix(sig, "Rar!\x1a\x07"):
		v.Format = "RAR4"
		if header[6] == 1 {
			v.Format = "RAR5"
		}
		r, e := rardecode.NewReader(f, rardecode.MaxDictionarySize(64<<20))
		if e != nil {
			return
		}
		for i := 0; ; i++ {
			if i >= 100000 || ctx.Err() != nil {
				return
			}
			h, e := r.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				return
			}
			if h.Encrypted || h.Solid {
				v.Issue = "加密或固实压缩包"
				return
			}
			if h.Mode().IsRegular() && h.UnPackedSize > 0 && !add(h.Name) {
				return
			}
		}
	default:
		return
	}
	slices.SortStableFunc(v.Entries, Natural)
	v.Count = len(v.Entries)
	v.Issue = ""
	if v.Count == 0 {
		v.Issue = "未找到图片"
	}
	return
}
func spine(z *zip.Reader, meta *Metadata) []string {
	read := func(p string, out any) bool {
		if !fs.ValidPath(p) {
			return false
		}
		f, e := z.Open(p)
		if e != nil {
			return false
		}
		defer f.Close()
		return xml.NewDecoder(io.LimitReader(f, 4<<20)).Decode(out) == nil
	}
	var container struct {
		Files []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if !read("META-INF/container.xml", &container) || len(container.Files) == 0 {
		return nil
	}
	opf := container.Files[0].Path
	var book struct {
		Title     string `xml:"metadata>title"`
		Author    string `xml:"metadata>creator"`
		Publisher string `xml:"metadata>publisher"`
		Language  string `xml:"metadata>language"`
		Items     []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Refs []struct {
			ID string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	if !read(opf, &book) {
		return nil
	}
	*meta = Metadata{Title: book.Title, Author: book.Author, Language: book.Language, Publisher: book.Publisher, Origin: "EPUB"}
	files := map[string]string{}
	for _, item := range book.Items {
		u, e := url.Parse(item.Href)
		if e == nil && !u.IsAbs() && u.Host == "" && !path.IsAbs(u.Path) {
			files[item.ID] = path.Join(path.Dir(opf), u.Path)
		}
	}
	var order []string
	for _, ref := range book.Refs {
		p := files[ref.ID]
		if !fs.ValidPath(p) {
			return nil
		}
		f, e := z.Open(p)
		if e != nil {
			return nil
		}
		f.Close()
		order = append(order, p)
	}
	return order
}
