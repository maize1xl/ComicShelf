package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testReader(t *testing.T, pool *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(filepath.Join(dir, "Book"), 0700))
	var imageData bytes.Buffer
	must(png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 60, 90))))
	must(os.WriteFile(filepath.Join(dir, "Book", "1.png"), imageData.Bytes(), 0600))
	must(os.WriteFile(filepath.Join(dir, "Book", "2.png"), imageData.Bytes(), 0600))
	var epub bytes.Buffer
	z := zip.NewWriter(&epub)
	for path, data := range map[string][]byte{"chapter.xhtml": []byte(`<html><body><p>Before</p><img src="one.png"/><p>Between</p><img src="two.png"/><p>After</p><script>malicious()</script><img src="https://external.invalid/image.png"/></body></html>`), "one.png": imageData.Bytes(), "two.png": imageData.Bytes()} {
		w, e := z.Create(path)
		must(e)
		_, e = w.Write(data)
		must(e)
	}
	must(z.Close())
	must(os.WriteFile(filepath.Join(dir, "test.epub"), epub.Bytes(), 0600))
	var root, source, epubSource, bookID, epubBook string
	must(pool.QueryRow(ctx, `WITH l AS(INSERT INTO libraries(name) VALUES('reader-tests') RETURNING id) INSERT INTO library_roots(library_id,root_path) SELECT id,$1 FROM l RETURNING id::text`, dir).Scan(&root))
	must(pool.QueryRow(ctx, `INSERT INTO sources(root_id,relative_path,format,page_count,entries,manual) VALUES($1::uuid,'Book','IMAGES',2,'["1.png","2.png"]','{"title":"Reader Work","kind":"卷","number":"1"}') RETURNING id::text`, root).Scan(&source))
	must(pool.QueryRow(ctx, `INSERT INTO sources(root_id,relative_path,format,page_count,entries,manual) VALUES($1::uuid,'test.epub','EPUB',0,'["chapter.xhtml"]','{"title":"Reader Work","kind":"卷","number":"2"}') RETURNING id::text`, root).Scan(&epubSource))
	must((api{pool: pool}).initializeShelf(ctx))
	must(pool.QueryRow(ctx, `SELECT book_id::text FROM sources WHERE id=$1::uuid`, source).Scan(&bookID))
	must(pool.QueryRow(ctx, `SELECT book_id::text FROM sources WHERE id=$1::uuid`, epubSource).Scan(&epubBook))
	t.Run("komga", func(t *testing.T) { testKomga(t, pool, root, bookID, source, dir, imageData.Bytes()) })
	path := "/api/v1/books/" + bookID
	var manifest struct {
		Progress progress
		Next     struct{ ID string }
		Source   struct {
			ID    string
			Total int
		}
	}
	must(json.Unmarshal(check("GET", path+"/reader", "", 200).Body.Bytes(), &manifest))
	if manifest.Source.ID != source || manifest.Source.Total != 2 || manifest.Next.ID != epubBook || manifest.Progress.Revision != 0 || manifest.Progress.Fit != "width" {
		t.Fatal("incorrect manifest")
	}
	check("GET", "/api/v1/sources/"+source+"/pages/2", "", 200)
	check("GET", "/api/v1/sources/"+source+"/pages/3", "", 404)
	value := progress{Source: source, MediaVersion: 1, Page: 2, Offset: .25, Mode: "double", Direction: "rtl", Fit: "width"}
	send := func(v progress, want int) {
		b, e := json.Marshal(v)
		must(e)
		check("PUT", path+"/progress", string(b), want)
	}
	send(value, 200)
	send(value, 409)
	must(json.Unmarshal(check("GET", path+"/reader", "", 200).Body.Bytes(), &manifest))
	if manifest.Progress.Page != 2 || manifest.Progress.Revision != 1 || manifest.Progress.Offset != .25 || manifest.Progress.Mode != "double" {
		t.Fatal("progress not restored")
	}
	value.Revision = 1
	value.Page = 3
	send(value, 400)
	value.Page = 1
	value.Completed = true
	send(value, 400)
	value.Page = 2
	send(value, 200)
	value.Revision = 2
	value.Source = epubSource
	send(value, 404)
	value.Source = source
	_, e := pool.Exec(ctx, `UPDATE sources SET media_version=2 WHERE id=$1::uuid`, source)
	must(e)
	send(value, 409)
	var other pgtype.UUID
	must(pool.QueryRow(ctx, `INSERT INTO users(username,password_hash,is_admin) VALUES('reader-isolation','unused',true) RETURNING id`).Scan(&other))
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) { c.Set("admin", db.AdminRow{ID: other}); c.Set("role", "admin") })
	(api{pool: pool}).reader(g)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path+"/reader", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	must(json.Unmarshal(w.Body.Bytes(), &manifest))
	if manifest.Progress.Revision != 0 || manifest.Progress.Page != 1 {
		t.Fatal("another user's progress leaked")
	}
	var doc struct {
		Blocks []struct {
			Text  string
			Image int
		}
		Images []string
		Text   string
	}
	must(json.Unmarshal(check("GET", "/api/v1/sources/"+epubSource+"/parts/1", "", 200).Body.Bytes(), &doc))
	if len(doc.Blocks) != 5 || doc.Blocks[1].Image != 1 || doc.Blocks[3].Image != 2 || len(doc.Images) != 2 || strings.Contains(doc.Text, "malicious") {
		t.Fatal("EPUB reading order or safety")
	}
	check("GET", "/api/v1/sources/"+epubSource+"/parts/1/images/1", "", 200)
	check("GET", "/api/v1/sources/"+epubSource+"/parts/1/images/2", "", 200)
	check("GET", "/api/v1/sources/"+epubSource+"/parts/1/images/3", "", 404)
	ep := progress{Source: epubSource, MediaVersion: 1, Page: 1, Offset: .5, Mode: "single", Direction: "ltr", Fit: "contain"}
	b, e := json.Marshal(ep)
	must(e)
	check("PUT", "/api/v1/books/"+epubBook+"/progress", string(b), 200)
	var locator string
	must(pool.QueryRow(ctx, `SELECT locator FROM reading_progress WHERE book_id=$1::uuid`, epubBook).Scan(&locator))
	if locator != "chapter.xhtml" {
		t.Fatal("EPUB locator not saved")
	}
}
