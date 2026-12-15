package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image/jpeg"
	"net/url"
	"strconv"
	"strings"
	"time"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"golang.org/x/image/webp"
)

const (
	opdsAtom         = "/opds/v1.2/catalog"
	opdsJSON         = "/opds/v2/catalog"
	opdsJSONType     = "application/opds+json"
	opdsNav          = "application/atom+xml;profile=opds-catalog;kind=navigation"
	opdsProgressType = "application/opds-progression+json"
	opdsProgressRel  = "http://opds-spec.org/progression"
	divinaType       = "application/divina+json"
)

func (a api) opdsReaders(r *gin.Engine, login gin.HandlerFunc) {
	// Preserve the old token endpoint and its scope and transport checks. Never
	// let a Web or Komga cookie silently sign in to OPDS.
	account := func(c *gin.Context) {
		if _, _, ok := c.Request.BasicAuth(); !ok {
			c.Header("WWW-Authenticate", `Basic realm="ComicShelf Readers", charset="UTF-8"`)
			fail(c, 401, "请使用本地账号登录")
			return
		}
		login(c)
	}
	legacy := r.Group("/api/v1", func(c *gin.Context) {
		mediaHeaders(c)
		c.Header("Cache-Control", "private, no-store")
		if _, pass, ok := c.Request.BasicAuth(); c.GetHeader("Authorization") == "" || ok && !(strings.HasPrefix(pass, "cs_") && len(pass) == 55) {
			account(c)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		a.authenticate(c)
		if !c.IsAborted() {
			c.Next()
		}
	}, a.authorize, func(c *gin.Context) {
		if c.GetBool("token") && !a.readerDevice(c, &komgaProof{}, false) {
			return
		}
		c.Next()
	})
	a.opds(legacy)
	g := readerRoutes{r.Group("/opds", account)}
	for _, path := range []string{"/v1.2/catalog", "/v2/catalog", ""} {
		g.GET(path, a.readerCatalog)
	}
	g.GET("/search", func(c *gin.Context) {
		c.Data(200, "application/opensearchdescription+xml", []byte(xml.Header+`<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/"><ShortName>ComicShelf</ShortName><Description>搜索授权漫画</Description><Url type="application/atom+xml;profile=opds-catalog" template="/opds/v1.2/catalog?q={searchTerms}"/></OpenSearchDescription>`))
	})
	g.GET("/books/:id/cover", a.opdsBook)
	g.GET("/books/:id/pages/:page", a.opdsBook)
	g.GET("/books/:id/manifest", a.opdsBook)
	g.GET("/books/:id/progression", a.opdsBook)
	g.PUT("/books/:id/progression", a.opdsBook)
}

// Bound the extra decode/encode memory used by parallel prefetch requests.
var opdsEncoders = make(chan struct{}, 2)

func opdsJPEG(c *gin.Context, data []byte) {
	select {
	case opdsEncoders <- struct{}{}:
		defer func() { <-opdsEncoders }()
	case <-c.Request.Context().Done():
		fail(c, 503, "图片转换超时")
		return
	}
	img, err := webp.Decode(bytes.NewReader(data))
	if failed(c, err) {
		return
	}
	var out bytes.Buffer
	if failed(c, jpeg.Encode(&out, img, &jpeg.Options{Quality: 92})) {
		return
	}
	c.Data(200, "image/jpeg", out.Bytes())
}

func (a api) readerCatalog(c *gin.Context) {
	modern := c.FullPath() == opdsJSON
	base := opdsAtom
	if modern {
		base = opdsJSON
	}
	page := pageNumber(c, "page")
	search := strings.TrimSpace(c.DefaultQuery("query", c.Query("q")))
	root, series := c.Query("root"), c.Query("series")
	if len(search) > 200 || strings.ContainsRune(search, 0) {
		fail(c, 400, "无效搜索")
		return
	}
	if root != "" && !a.allowObject(c, "root", root) {
		return
	}
	if series != "" && !a.allowObject(c, "series", series) {
		return
	}
	books := series != "" || search != "" || c.Query("all") == "1" || c.FullPath() == "/api/v1/opds"
	mime := opdsNav
	if books {
		mime = opdsType
	}
	if modern {
		mime = opdsJSONType
	}
	link := func(n int) string {
		v := url.Values{"page": {strconv.Itoa(n)}}
		if root != "" {
			v.Set("root", root)
		}
		if series != "" {
			v.Set("series", series)
		}
		if search != "" {
			v.Set("query", search)
		}
		if books {
			v.Set("all", "1")
		}
		return base + "?" + v.Encode()
	}
	start := opdsNav
	if modern {
		start = opdsJSONType
	}
	now := time.Now().UTC().Format(time.RFC3339)
	feed := opdsFeed{PSE: "http://vaemendis.net/opds-pse/ns", Author: "ComicShelf", Title: "ComicShelf", ID: fmt.Sprintf("urn:comicshelf:opds:%x", digest(link(page))), Updated: now, Links: []opdsLink{{"self", mime, link(page)}, {"start", start, base}}}
	nav, pubs := []gin.H{}, []gin.H{}
	addNav := func(id, title, href, typ string) {
		if modern {
			nav = append(nav, gin.H{"href": href, "title": title, "type": opdsJSONType, "rel": "subsection"})
			return
		}
		feed.Entries = append(feed.Entries, opdsEntry{ID: "urn:comicshelf:" + id, Title: title, Updated: now, Links: []opdsLink{{"subsection", typ, href}}})
	}
	ctx := c.Request.Context()
	uid := c.MustGet("admin").(db.AdminRow).ID
	// Same source choice and visible media as the Komga reader. Limit before encoding.
	where := ` WHERE t.merged_into IS NULL AND ` + scopeSQL(c, "t.root_id")
	offset := (page - 1) * 30
	args := []any{uid, offset}
	var query string
	switch {
	case !books && root == "":
		if page == 1 {
			addNav("all", "全部漫画", base+"?all=1", opdsType)
		}
		query = `SELECT r.id::text,l.name FROM library_roots r JOIN libraries l ON l.id=r.library_id WHERE ` + scopeSQL(c, "r.id") + ` ORDER BY l.name,r.id LIMIT 31 OFFSET $1`
		args = []any{offset}
	case !books:
		query = `SELECT DISTINCT t.id::text,coalesce(nullif(t.chinese_title,''),t.title)` + komgaFrom + where + ` AND t.root_id=$3::uuid ORDER BY 2,1 LIMIT 31 OFFSET $2`
		args = append(args, root)
	default:
		query = `SELECT b.id::text,coalesce(nullif(t.chinese_title,''),t.title),e.name,b.kind,b.number,t.description,t.author,src.page_count,src.indexed_at,coalesce(p.page,0),p.updated_at,current_progress.state IS NOT NULL AND current_progress.state<>'unread'` + komgaFrom + where + `
 AND ($3='' OR t.root_id::text=$3) AND ($4='' OR t.id::text=$4) AND ($5='' OR strpos(lower(concat_ws(' ',t.title,t.chinese_title,array_to_string(t.aliases,' '),t.author,e.name,b.number)),lower($5))>0)
 ORDER BY 2,t.id,e.name,b.position,b.id LIMIT 31 OFFSET $2`
		args = append(args, root, series, search)
	}
	rows, err := a.pool.Query(ctx, query, args...)
	if failed(c, err) {
		return
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n == 30 {
			feed.Links = append(feed.Links, opdsLink{"next", mime, link(page + 1)})
			break
		}
		var id, title string
		if !books {
			if failed(c, rows.Scan(&id, &title)) {
				return
			}
			if root == "" {
				addNav(id, title, base+"?root="+id, opdsNav)
			} else {
				addNav(id, title, base+"?series="+id, opdsType)
			}
			continue
		}
		var edition, kind, number, summary, author string
		var total, last int
		var modified time.Time
		var readAt *time.Time
		var valid bool
		if failed(c, rows.Scan(&id, &title, &edition, &kind, &number, &summary, &author, &total, &modified, &last, &readAt, &valid)) {
			return
		}
		title = strings.TrimSpace(title + " " + strings.TrimSpace(edition+" "+kind+number))
		stamp := modified.UTC().Format(time.RFC3339)
		prefix := "/opds/books/" + id
		if modern {
			meta := gin.H{"title": title, "identifier": "urn:uuid:" + id, "modified": stamp, "description": summary, "numberOfPages": total}
			if author != "" {
				meta["author"] = author
			}
			pubs = append(pubs, gin.H{"metadata": meta, "images": []gin.H{{"href": prefix + "/cover?cs_static=cover", "type": "image/jpeg"}}, "links": []gin.H{{"rel": "http://opds-spec.org/acquisition", "type": divinaType, "href": prefix + "/manifest"}, {"rel": opdsProgressRel, "type": opdsProgressType, "href": prefix + "/progression"}}})
			continue
		}
		stream := &pseLink{opdsLink: opdsLink{"http://vaemendis.net/opds-pse/stream", "image/jpeg", prefix + "/pages/{pageNumber}?cs_static=page"}, Count: total}
		if valid && readAt != nil {
			stream.Last = last
			stream.Date = readAt.UTC().Format(time.RFC3339)
		}
		links := []opdsLink{{"http://opds-spec.org/image/thumbnail", "image/jpeg", prefix + "/cover?cs_static=cover"}}
		if c.GetBool("reader_divina") {
			links = append(links, opdsLink{"http://opds-spec.org/acquisition", divinaType, prefix + "/manifest"})
		}
		links = append(links, opdsLink{opdsProgressRel, opdsProgressType, prefix + "/progression"})
		feed.Entries = append(feed.Entries, opdsEntry{ID: "urn:uuid:" + id, Title: title, Updated: stamp, Summary: summary, Stream: stream, Links: links})
	}
	if failed(c, rows.Err()) {
		return
	}
	if page > 1 {
		feed.Links = append(feed.Links, opdsLink{"previous", mime, link(page - 1)})
	}
	if modern {
		links := []gin.H{{"rel": "search", "href": base + "{?query}", "templated": true, "type": mime}}
		for _, l := range feed.Links {
			links = append(links, gin.H{"rel": l.Rel, "href": l.Href, "type": l.Type})
		}
		out := gin.H{"metadata": gin.H{"title": feed.Title, "modified": now, "itemsPerPage": 30, "currentPage": page}, "links": links}
		if books {
			out["publications"] = pubs
		} else {
			out["navigation"] = nav
		}
		c.Header("Content-Type", mime)
		c.JSON(200, out)
		return
	}
	feed.Links = append(feed.Links, opdsLink{"search", "application/opensearchdescription+xml", "/opds/search"})
	data, err := xml.Marshal(feed)
	if !failed(c, err) {
		c.Data(200, mime, append([]byte(xml.Header), data...))
	}
}
