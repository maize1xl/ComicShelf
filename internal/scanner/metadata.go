package scanner

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"golang.org/x/net/html"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func ReadPart(dir, source, entry string) (string, []string, error) {
	canonical, e := Canonical(dir)
	if e != nil || canonical != dir || !fs.ValidPath(source) || !fs.ValidPath(entry) || strings.ContainsAny(source+entry, "\\:\x00") {
		return "", nil, fs.ErrInvalid
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return "", nil, e
	}
	defer root.Close()
	p := filepath.FromSlash(source)
	stat, e := root.Lstat(p)
	if e != nil || !stat.Mode().IsRegular() {
		return "", nil, fs.ErrInvalid
	}
	f, e := root.Open(p)
	if e != nil {
		return "", nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !os.SameFile(info, stat) {
		return "", nil, fs.ErrInvalid
	}
	z, e := zip.NewReader(f, info.Size())
	if e != nil {
		return "", nil, e
	}
	return epubPart(z, entry)
}
func comicInfo(z *zip.Reader) Metadata {
	var x struct{ Series, Writer, Publisher, Number, LanguageISO, Translator string }
	for _, f := range z.File {
		if !strings.EqualFold(path.Base(f.Name), "comicinfo.xml") || f.UncompressedSize64 > 1<<20 {
			continue
		}
		r, e := f.Open()
		if e != nil {
			continue
		}
		defer r.Close()
		if xml.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&x) == nil {
			return Metadata{Title: x.Series, Author: x.Writer, Publisher: x.Publisher, Number: x.Number, Language: x.LanguageISO, Group: x.Translator, Origin: "ComicInfo.xml"}
		}
	}
	return Metadata{}
}
func Merge(m, b Metadata) Metadata {
	if b.Origin == "" {
		return m
	}
	m.Origin = b.Origin + " + " + m.Origin
	if b.Title != "" {
		m.Title = b.Title
	}
	if b.Author != "" {
		m.Author = b.Author
	}
	if b.Publisher != "" {
		m.Publisher = b.Publisher
	}
	if b.Language != "" {
		m.Language = b.Language
	}
	if b.Group != "" {
		m.Group = b.Group
	}
	if b.Number != "" {
		m.Number = b.Number
		m.Kind = "卷"
	}
	return m
}
func localHref(base, href string) string {
	u, e := url.Parse(href)
	if e != nil || u.IsAbs() || u.Host != "" || u.Path == "" || path.IsAbs(u.Path) || strings.ContainsAny(u.Path, "\\:\x00") {
		return ""
	}
	p := path.Join(path.Dir(base), u.Path)
	if !fs.ValidPath(p) {
		return ""
	}
	return p
}

// Only return text and in-archive images. Never serve active XHTML to the browser.
func epubPart(z *zip.Reader, entry string) (string, []string, error) {
	if imageFile(entry) {
		return "", []string{entry}, nil
	}
	r, e := z.Open(entry)
	if e != nil {
		return "", nil, e
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if e != nil || len(data) > 4<<20 {
		return "", nil, ErrCoverLimit
	}
	t := html.NewTokenizer(strings.NewReader(string(data)))
	var text strings.Builder
	var images []string
	skip := ""
	for {
		kind := t.Next()
		if kind == html.ErrorToken {
			if t.Err() != io.EOF {
				return "", nil, t.Err()
			}
			break
		}
		tok := t.Token()
		if skip != "" {
			if kind == html.EndTagToken && tok.Data == skip {
				skip = ""
			}
			continue
		}
		switch kind {
		case html.TextToken:
			text.WriteString(tok.Data)
		case html.StartTagToken, html.SelfClosingTagToken:
			switch tok.Data {
			case "script", "style", "head":
				if kind == html.StartTagToken {
					skip = tok.Data
				}
			case "p", "br", "h1", "h2", "div":
				text.WriteByte('\n')
			case "img", "image":
				for _, a := range tok.Attr {
					if a.Key == "src" || a.Key == "href" || a.Key == "xlink:href" {
						p := localHref(entry, a.Val)
						if imageFile(p) && len(images) < 512 {
							images = append(images, p)
						}
					}
				}
			}
		}
	}
	if text.Len() == 0 && len(images) == 0 {
		return "", nil, errors.New("empty spine part")
	}
	return strings.TrimSpace(text.String()), images, nil
}
