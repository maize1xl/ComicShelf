package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"comicshelf/internal/scanner"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type opdsLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Href string `xml:"href,attr"`
}

type pseLink struct {
	opdsLink
	Count int    `xml:"pse:count,attr"`
	Last  int    `xml:"pse:lastRead,attr,omitempty"`
	Date  string `xml:"pse:lastReadDate,attr,omitempty"`
}
type opdsEntry struct {
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Summary string     `xml:"summary"`
	Links   []opdsLink `xml:"link"`
	Stream  *pseLink   `xml:"-"`
}

func (entry opdsEntry) MarshalXML(enc *xml.Encoder, start xml.StartElement) error {
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	for _, field := range []struct {
		name  string
		value any
	}{{"id", entry.ID}, {"title", entry.Title}, {"updated", entry.Updated}, {"summary", entry.Summary}, {"link", entry.Links}, {"link", entry.Stream}} {
		if err := enc.EncodeElement(field.value, xml.StartElement{Name: xml.Name{Local: field.name}}); err != nil {
			return err
		}
	}
	return enc.EncodeToken(start.End())
}

type opdsFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	PSE     string      `xml:"xmlns:pse,attr,omitempty"`
	Author  string      `xml:"author>name"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Links   []opdsLink  `xml:"link"`
	Entries []opdsEntry `xml:"entry"`
}

const opdsType = "application/atom+xml;profile=opds-catalog;kind=acquisition"

func opdsMIME(format string) string {
	switch format {
	case "ZIP":
		return "application/vnd.comicbook+zip"
	case "RAR4", "RAR5":
		return "application/vnd.comicbook-rar"
	case "7Z":
		return "application/x-cb7"
	case "PDF":
		return "application/pdf"
	case "EPUB":
		return "application/epub+zip"
	}
	return ""
}

func (a api) opds(g *gin.RouterGroup) {
	g.GET("/opds", func(c *gin.Context) {
		if c.GetBool("token") {
			a.opdsCatalog(c)
			return
		}
		a.readerCatalog(c)
	})
	g.GET("/opds/search", func(c *gin.Context) {
		c.Data(200, "application/opensearchdescription+xml", []byte(xml.Header+`<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/"><ShortName>ComicShelf</ShortName><Description>搜索授权漫画</Description><Url type="application/atom+xml;profile=opds-catalog" template="/api/v1/opds?q={searchTerms}"/></OpenSearchDescription>`))
	})
	g.GET("/opds/sources/:id/cover", a.coverHandler())
	g.GET("/opds/sources/:id/file", func(c *gin.Context) {
		if !hasScope(c, "download:read") {
			fail(c, 403, "原文件下载需要独立授权")
			return
		}
		a.opdsFile(c)
	})
}

func (a api) opdsCatalog(c *gin.Context) {
	page := pageNumber(c, "page")
	q := strings.TrimSpace(c.Query("q"))
	if len(q) > 200 {
		fail(c, 400, "搜索内容过长")
		return
	}
	// Use the same effective root list as all other token requests. OPDS requires
	// a personal access token even when a browser session is also present.
	roots := c.GetStringSlice("roots")
	rows, err := a.pool.Query(c.Request.Context(), `SELECT s.id::text,coalesce(nullif(t.chinese_title,''),t.title),t.title,s.relative_path,s.format,coalesce(r.scanned_at,now()) FROM sources s JOIN library_roots r ON r.id=s.root_id JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id JOIN shelf_series t ON t.id=e.series_id WHERE s.root_id::text=ANY($1::text[]) AND NOT s.missing AND s.issue='' AND s.page_count>0 AND s.format IN ('ZIP','RAR4','RAR5','7Z','PDF','EPUB') AND ($2='' OR strpos(lower(coalesce(t.chinese_title,'')||' '||t.title||' '||s.relative_path),lower($2))>0) ORDER BY coalesce(nullif(t.chinese_title,''),t.title),s.relative_path,s.id LIMIT 31 OFFSET $3`, roots, q, (page-1)*30)
	if failed(c, err) {
		return
	}
	defer rows.Close()
	link := func(n int) string { return "/api/v1/opds?" + url.Values{"page": {strconv.Itoa(n)}, "q": {q}}.Encode() }
	feed := opdsFeed{Author: "ComicShelf", ID: "urn:comicshelf:catalog", Title: "ComicShelf", Updated: time.Now().UTC().Format(time.RFC3339), Links: []opdsLink{{"self", opdsType, link(page)}, {"start", opdsType, "/api/v1/opds"}, {"search", "application/opensearchdescription+xml", "/api/v1/opds/search"}}}
	for rows.Next() {
		var id, title, original, path, format string
		var updated time.Time
		if failed(c, rows.Scan(&id, &title, &original, &path, &format, &updated)) {
			return
		}
		if len(feed.Entries) == 30 {
			feed.Links = append(feed.Links, opdsLink{"next", opdsType, link(page + 1)})
			break
		}
		item := opdsEntry{ID: "urn:uuid:" + id, Title: title + " · " + filepath.Base(path), Updated: updated.UTC().Format(time.RFC3339), Summary: original, Links: []opdsLink{{"http://opds-spec.org/image/thumbnail", "image/webp", "/api/v1/opds/sources/" + id + "/cover?cs_static=cover"}}}
		if c.GetBool("reader_download") && hasScope(c, "download:read") {
			item.Links = append(item.Links, opdsLink{"http://opds-spec.org/acquisition", opdsMIME(format), "/api/v1/opds/sources/" + id + "/file?cs_static=download"})
		}
		feed.Entries = append(feed.Entries, item)
	}
	if failed(c, rows.Err()) {
		return
	}
	if page > 1 {
		feed.Links = append(feed.Links, opdsLink{"previous", opdsType, link(page - 1)})
	}
	data, err := xml.Marshal(feed)
	if failed(c, err) {
		return
	}
	c.Data(200, opdsType, append([]byte(xml.Header), data...))
}

func (a api) opdsFile(c *gin.Context) {
	var root, relative, format string
	err := a.pool.QueryRow(c.Request.Context(), `SELECT r.root_path,s.relative_path,s.format FROM sources s JOIN library_roots r ON r.id=s.root_id WHERE s.id=$1::uuid AND NOT s.missing AND s.issue=''`, c.Param("id")).Scan(&root, &relative, &format)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, 404, "来源不存在")
		return
	}
	if failed(c, err) {
		return
	}
	contentType := opdsMIME(format)
	if contentType == "" || !fs.ValidPath(relative) || strings.ContainsAny(relative, "\\:\x00") {
		fail(c, 422, "此来源不提供原文件下载")
		return
	}
	canonical, err := scanner.Canonical(root)
	if err != nil || canonical != root {
		fail(c, 404, "资源目录不可用")
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		fail(c, 404, "资源目录不可用")
		return
	}
	defer dir.Close()
	info, err := dir.Lstat(filepath.FromSlash(relative))
	if err != nil || !info.Mode().IsRegular() {
		fail(c, 404, "来源不可用")
		return
	}
	f, err := dir.Open(filepath.FromSlash(relative))
	if err != nil {
		fail(c, 404, "来源不可用")
		return
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		fail(c, 409, "来源已变化")
		return
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(relative)}))
	c.Header("ETag", fmt.Sprintf(`"%x-%x"`, actual.Size(), actual.ModTime().UnixNano()))
	http.ServeContent(c.Writer, c.Request, filepath.Base(relative), actual.ModTime(), f)
}
