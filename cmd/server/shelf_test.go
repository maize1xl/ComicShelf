package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testShelf(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx := context.Background()
	var root string
	if e := p.QueryRow(ctx, `SELECT id::text FROM library_roots LIMIT 1`).Scan(&root); e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 3; i++ {
		_, e := p.Exec(ctx, `INSERT INTO sources(root_id,relative_path,format,page_count,manual) VALUES($1::uuid,$2,'ZIP',10,jsonb_build_object('title','稳定作品','author','测试作者','kind','卷','number',$3::text))`, root, fmt.Sprintf("stable/Vol.%d.cbz", i), fmt.Sprint(i))
		if e != nil {
			t.Fatal(e)
		}
	}
	a := api{pool: p}
	if e := a.initializeShelf(ctx); e != nil {
		t.Fatal(e)
	}
	type item struct {
		ID       string
		Revision int64
		Books    int
		Volumes  []struct {
			ID       string
			SourceID string `json:"source_id"`
		}
	}
	list := func(query string) []item {
		var r struct{ Items []item }
		w := check("GET", "/api/v1/shelf?"+query, "", 200)
		if e := json.Unmarshal(w.Body.Bytes(), &r); e != nil {
			t.Fatal(e)
		}
		return r.Items
	}
	works := list("q=稳定作品")
	if len(works) != 1 || works[0].Books != 3 {
		t.Fatal("unexpected grouping", works)
	}
	id := works[0].ID
	detail := func() item {
		var d item
		if e := json.Unmarshal(check("GET", "/api/v1/shelf/"+id, "", 200).Body.Bytes(), &d); e != nil {
			t.Fatal(e)
		}
		return d
	}
	before := detail()
	_, e := p.Exec(ctx, `UPDATE sources SET relative_path='renamed/'||relative_path WHERE relative_path LIKE 'stable/%'`)
	if e != nil {
		t.Fatal(e)
	}
	if e = a.initializeShelf(ctx); e != nil {
		t.Fatal(e)
	}
	after := detail()
	if before.ID != after.ID || before.Revision != after.Revision || before.Volumes[0].ID != after.Volumes[0].ID {
		t.Fatal("identity changed during rescan")
	}
	send := func(path string, v any, code int) {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		check("PUT", path, string(b), code)
	}
	base := "/api/v1/shelf/" + id
	metadata := map[string]any{"revision": after.Revision, "title": "稳定作品", "author": "测试作者", "description": "保留的简介", "tags": []string{"奇幻"}, "aliases": []string{"另一个名字"}, "status": "已完结", "cover": after.Volumes[0].SourceID}
	metadata["chinese_title"] = "星光档案"
	metadata["translation_note"] = "测试暂译"
	send(base, metadata, 204)
	send(base, metadata, 409)
	if len(list("q=星光档案")) != 1 || len(list("q=稳定作品")) != 1 {
		t.Fatal("bilingual title search failed")
	}
	if len(list("q=另一个名字&tag=奇幻&format=ZIP&status=已完结")) != 1 {
		t.Fatal("combined filters")
	}
	if len(list("q=稳定作品&format=PDF")) != 0 {
		t.Fatal("format filter")
	}
	if len(list("q=稳定作品&sort=random&seed=stable")) != 1 {
		t.Fatal("random list")
	}
	d := detail()
	var cover bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 90, 120))
	for i := range img.Pix {
		img.Pix[i] = byte((i*29 + i/31) % 256)
	}
	if e := png.Encode(&cover, img); e != nil {
		t.Fatal(e)
	}
	metadata["revision"] = d.Revision
	metadata["image"] = base64.StdEncoding.EncodeToString(cover.Bytes())
	send(base, metadata, 204)
	if w := check("GET", base+"/cover", "", 200); w.Header().Get("Content-Type") != "image/webp" {
		t.Fatal("custom cover not normalized")
	}
	d = detail()
	metadata["revision"] = d.Revision
	metadata["image"] = ""
	metadata["clear_image"] = true
	send(base, metadata, 204)
	check("GET", base+"/cover", "", 404)
	d = detail()
	ids := []string{d.Volumes[2].ID, d.Volumes[1].ID, d.Volumes[0].ID}
	send(base+"/structure", map[string]any{"revision": d.Revision, "action": "order", "books": ids}, 200)
	d = detail()
	if d.Volumes[0].ID != ids[0] {
		t.Fatal("order not persisted")
	}
	send(base+"/structure", map[string]any{"revision": d.Revision, "action": "split", "title": "拆分作品", "books": []string{ids[0]}}, 200)
	split := list("q=拆分作品")
	if len(split) != 1 || split[0].Books != 1 {
		t.Fatal("split failed")
	}
	send("/api/v1/shelf/"+split[0].ID+"/structure", map[string]any{"revision": split[0].Revision, "action": "merge", "target": id}, 200)
	d = detail()
	if d.Books != 3 {
		t.Fatal("merge lost books")
	}
	var count int
	if e = p.QueryRow(ctx, `SELECT count(DISTINCT book_id) FROM sources WHERE relative_path LIKE 'renamed/stable/%'`).Scan(&count); e != nil || count != 3 {
		t.Fatal("book links lost", e)
	}
	check("GET", "/api/v1/shelf/not-a-uuid", "", 400)
	check("GET", "/api/v1/shelf?root=invalid", "", 400)
}
