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

type EPUBBlock struct {
	Text  string `json:"text,omitempty"`
	Image int    `json:"image,omitempty"`
}
type EPUBDocument struct {
	Text   string      `json:"text"`
	Images []string    `json:"images"`
	Blocks []EPUBBlock `json:"blocks"`
}

func ReadPart(dir, source, entry string) (string, []string, error) {
	doc, e := ReadDocument(dir, source, entry)
	return doc.Text, doc.Images, e
}
func ReadDocument(dir, source, entry string) (EPUBDocument, error) {
	canonical, e := Canonical(dir)
	if e != nil || canonical != dir || !fs.ValidPath(source) || !fs.ValidPath(entry) || strings.ContainsAny(source+entry, "\\:\x00") {
		return EPUBDocument{}, fs.ErrInvalid
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return EPUBDocument{}, e
	}
	defer root.Close()
	p := filepath.FromSlash(source)
	stat, e := root.Lstat(p)
	if e != nil || !stat.Mode().IsRegular() {
		return EPUBDocument{}, fs.ErrInvalid
	}
	f, e := root.Open(p)
	if e != nil {
		return EPUBDocument{}, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !os.SameFile(info, stat) {
		return EPUBDocument{}, fs.ErrInvalid
	}
	z, e := zip.NewReader(f, info.Size())
	if e != nil {
		return EPUBDocument{}, e
	}
	return epubDocument(z, entry)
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
	doc, e := epubDocument(z, entry)
	return doc.Text, doc.Images, e
}
func epubDocument(z *zip.Reader, entry string) (EPUBDocument, error) {
	if imageFile(entry) {
		return EPUBDocument{Images: []string{entry}, Blocks: []EPUBBlock{{Image: 1}}}, nil
	}
	r, e := z.Open(entry)
	if e != nil {
		return EPUBDocument{}, e
	}
	defer r.Close()
	data, e := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if e != nil || len(data) > 4<<20 {
		return EPUBDocument{}, ErrCoverLimit
	}
	t := html.NewTokenizer(strings.NewReader(string(data)))
	var text strings.Builder
	var chunk strings.Builder
	var blocks []EPUBBlock
	flush := func() {
		if s := strings.TrimSpace(chunk.String()); s != "" {
			blocks = append(blocks, EPUBBlock{Text: s})
		}
		chunk.Reset()
	}
	var images []string
	skip := ""
	for {
		kind := t.Next()
		if kind == html.ErrorToken {
			if t.Err() != io.EOF {
				return EPUBDocument{}, t.Err()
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
			chunk.WriteString(tok.Data)
		case html.StartTagToken, html.SelfClosingTagToken:
			switch tok.Data {
			case "script", "style", "head":
				if kind == html.StartTagToken {
					skip = tok.Data
				}
			case "p", "br", "h1", "h2", "div":
				text.WriteByte('\n')
				chunk.WriteByte('\n')
			case "img", "image":
				for _, a := range tok.Attr {
					if a.Key == "src" || a.Key == "href" || a.Key == "xlink:href" {
						p := localHref(entry, a.Val)
						if imageFile(p) && len(images) < 512 {
							flush()
							images = append(images, p)
							blocks = append(blocks, EPUBBlock{Image: len(images)})
						}
					}
				}
			}
		}
	}
	if text.Len() == 0 && len(images) == 0 {
		return EPUBDocument{}, errors.New("empty spine part")
	}
	flush()
	return EPUBDocument{Text: strings.TrimSpace(text.String()), Images: images, Blocks: blocks}, nil
}
