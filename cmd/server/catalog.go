package main

import (
	"comicshelf/internal/db"
	"comicshelf/internal/scanner"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type book struct {
	ID        string           `json:"id"`
	Path      string           `json:"path"`
	Format    string           `json:"format"`
	Pages     int              `json:"pages"`
	Parts     int              `json:"parts"`
	Issue     string           `json:"issue"`
	Missing   bool             `json:"missing"`
	Metadata  scanner.Metadata `json:"meta"`
	Version   int64            `json:"version"`
	Locked    bool             `json:"locked"`
	Encoding  string           `json:"encoding"`
	Duplicate bool             `json:"duplicate"`
}
type series struct {
	Title  string   `json:"title"`
	Books  []*book  `json:"books"`
	Gaps   []string `json:"gaps"`
	Pages  int      `json:"pages"`
	Review bool     `json:"review"`
}

func bookOrder(b *book) float64 {
	n := strings.Split(b.Metadata.Number, "–")[0]
	switch n {
	case "上":
		return 1
	case "中":
		return 2
	case "下":
		return 3
	}
	v, e := strconv.ParseFloat(n, 64)
	if e != nil {
		return 1e12
	}
	return v
}
func groupBooks(books []*book) []*series {
	groups := map[string]*series{}
	var result []*series
	for _, b := range books {
		if b.Missing || b.Issue != "" && !b.Locked {
			continue
		}
		m := b.Metadata
		k := strings.ToLower(strings.Join([]string{m.Title, m.Author}, "\x00"))
		s := groups[k]
		if s == nil {
			s = &series{Title: m.Title}
			groups[k] = s
			result = append(result, s)
		}
		s.Books = append(s.Books, b)
		s.Pages += b.Pages
		s.Review = s.Review || m.Review != "" || b.Issue != ""
	}
	for _, s := range result {
		slices.SortStableFunc(s.Books, func(a, b *book) int {
			if a.Metadata.Edition != b.Metadata.Edition {
				return scanner.Natural(a.Metadata.Edition, b.Metadata.Edition)
			}
			if a.Metadata.Publisher != b.Metadata.Publisher {
				return scanner.Natural(a.Metadata.Publisher, b.Metadata.Publisher)
			}
			if a.Metadata.Kind != b.Metadata.Kind {
				return strings.Compare(a.Metadata.Kind, b.Metadata.Kind)
			}
			if bookOrder(a) < bookOrder(b) {
				return -1
			}
			if bookOrder(a) > bookOrder(b) {
				return 1
			}
			return scanner.Natural(a.Path, b.Path)
		})
		prev := map[string]int{}
		seen := map[string]*book{}
		for _, b := range s.Books {
			m := b.Metadata
			if m.Number == "" {
				continue
			}
			k := m.Edition + "/" + m.Publisher + "/" + m.Kind
			id := k + "/" + m.Number
			if first := seen[id]; first != nil {
				first.Duplicate = true
				b.Duplicate = true
				s.Review = true
			}
			seen[id] = b
			if m.Kind != "卷" && m.Kind != "话" {
				continue
			}
			parts := strings.Split(m.Number, "–")
			n, e := strconv.Atoi(parts[0])
			if e != nil || n < 1 || n > 999999 {
				continue
			}
			end, e := strconv.Atoi(parts[len(parts)-1])
			if e != nil || end < n || end > 999999 {
				continue
			}
			if last := prev[k]; last > 0 && n > last+1 {
				gap := strconv.Itoa(last + 1)
				if n > last+2 {
					gap += fmt.Sprintf("–%d", n-1)
				}
				s.Gaps = append(s.Gaps, strings.TrimSpace(m.Edition+" 缺第 "+gap+" "+m.Kind))
				s.Review = true
			}
			prev[k] = max(prev[k], end)
		}
	}
	slices.SortStableFunc(result, func(a, b *series) int { return scanner.Natural(a.Title, b.Title) })
	return result
}
func (a api) catalog(g *gin.RouterGroup) {
	g.GET("/libraries/:id/catalog", func(c *gin.Context) {
		var id pgtype.UUID
		if id.Scan(c.Param("id")) != nil {
			fail(c, 400, "无效的目录编号")
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,relative_path,format,page_count,jsonb_array_length(entries),issue,missing,embedded,manual,edit_version,encoding_hint FROM sources WHERE root_id=$1 AND cleaned_at IS NULL ORDER BY relative_path`, id)
		if failed(c, e) {
			return
		}
		defer rows.Close()
		var books []*book
		var pending []*book
		for rows.Next() {
			b := new(book)
			var embedded scanner.Metadata
			var manual *scanner.Metadata
			if failed(c, rows.Scan(&b.ID, &b.Path, &b.Format, &b.Pages, &b.Parts, &b.Issue, &b.Missing, &embedded, &manual, &b.Version, &b.Encoding)) {
				return
			}
			b.Metadata = scanner.Merge(scanner.Guess(b.Path, b.Format), embedded)
			if manual != nil {
				b.Metadata = *manual
				b.Locked = true
			}
			if b.Missing || b.Issue != "" && !b.Locked {
				pending = append(pending, b)
			}
			books = append(books, b)
		}
		if failed(c, rows.Err()) {
			return
		}
		c.JSON(200, gin.H{"series": groupBooks(books), "pending": pending})
	})
	g.PUT("/sources/:id/metadata", a.editMetadata)
	g.GET("/sources/:id/parts/:part", func(c *gin.Context) {
		var id pgtype.UUID
		n, e := strconv.ParseUint(c.Param("part"), 10, 31)
		if e != nil || n < 1 || id.Scan(c.Param("id")) != nil {
			fail(c, 400, "无效的章节")
			return
		}
		var dir, source, entry string
		e = a.pool.QueryRow(c.Request.Context(), `SELECT r.root_path,s.relative_path,s.entries->>($2::int) FROM sources s JOIN library_roots r ON s.root_id=r.id WHERE s.id=$1 AND s.format='EPUB' AND NOT missing AND jsonb_array_length(s.entries)>$2::int`, id, int(n)-1).Scan(&dir, &source, &entry)
		if errors.Is(e, pgx.ErrNoRows) {
			fail(c, 404, "章节不存在")
			return
		}
		if failed(c, e) {
			return
		}
		doc, e := scanner.ReadDocument(dir, source, entry)
		if e != nil {
			fail(c, 422, "章节不可用")
			return
		}
		c.JSON(200, gin.H{"locator": entry, "text": doc.Text, "images": doc.Images, "blocks": doc.Blocks})
	})
}
func (a api) editMetadata(c *gin.Context) {
	var id pgtype.UUID
	var p struct {
		Version  int64             `json:"version"`
		Meta     *scanner.Metadata `json:"meta"`
		Encoding string            `json:"encoding"`
		Reset    bool              `json:"reset"`
	}
	if id.Scan(c.Param("id")) != nil || c.ShouldBindJSON(&p) != nil || p.Version < 0 || !slices.Contains([]string{"", "big5", "gb18030", "sjis"}, p.Encoding) {
		fail(c, 400, "无效的修正参数")
		return
	}
	if p.Reset {
		p.Meta = nil
		p.Encoding = ""
	} else {
		m := p.Meta
		if m == nil || strings.TrimSpace(m.Title) == "" || !slices.Contains([]string{"单册", "卷", "话", "特别篇"}, m.Kind) {
			fail(c, 400, "请填写作品名称和类型")
			return
		}
		for _, v := range []*string{&m.Title, &m.Number, &m.Author, &m.Edition, &m.Publisher, &m.Group, &m.Language, &m.Status, &m.Declared} {
			*v = strings.TrimSpace(*v)
			if utf8.RuneCountInString(*v) > 300 || strings.ContainsRune(*v, 0) {
				fail(c, 400, "单个字段最多 300 字")
				return
			}
		}
		m.Origin = "人工锁定"
		m.Review = ""
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	if failed(c, shelfLock(ctx, tx)) {
		return
	}
	var format, issue, old, status string
	e = tx.QueryRow(ctx, `SELECT s.format,s.issue,s.encoding_hint,r.status FROM sources s JOIN library_roots r ON s.root_id=r.id WHERE s.id=$1 AND s.edit_version=$2 AND NOT s.missing FOR UPDATE OF r,s`, id, p.Version).Scan(&format, &issue, &old, &status)
	if errors.Is(e, pgx.ErrNoRows) || status == "running" {
		fail(c, 409, "来源已变更或正在扫描，请刷新重试")
		return
	}
	if failed(c, e) {
		return
	}
	if p.Encoding != "" && format != "ZIP" {
		fail(c, 400, "仅 ZIP 支持编码修正")
		return
	}
	_, e = tx.Exec(ctx, `UPDATE sources SET manual=$2,edit_version=edit_version+1,encoding_hint=$3,stamp=CASE WHEN encoding_hint<>$3 THEN '' ELSE stamp END,issue=CASE WHEN encoding_hint<>$3 THEN '编码已修改，请重新扫描' ELSE issue END WHERE id=$1`, id, p.Meta, p.Encoding)
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `INSERT INTO catalog_changes(source_id,actor,value) VALUES($1,$2,$3)`, id, c.MustGet("admin").(db.AdminRow).ID, p)
	if failed(c, e) || failed(c, syncShelf(ctx, tx)) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.JSON(200, gin.H{"rescan": old != p.Encoding})
}
