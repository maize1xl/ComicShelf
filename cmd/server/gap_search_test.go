package main

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"strings"
	"testing"
)

func testGapFlow(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder, series, edition, root, item, preview string) {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`WITH added AS (INSERT INTO shelf_books(edition_id,match_key,kind,number) SELECT $1::uuid,n,'卷',n FROM unnest(array['1–11','13','12','1']) n RETURNING id,number) INSERT INTO sources(root_id,book_id,relative_path,format,page_count,missing) SELECT $2::uuid,id,'gap-fixture-'||number,'ZIP',case when number='1–11' then 220 else 20 end,number='12' FROM added`, edition, root)
	defer func() {
		exec(`DELETE FROM sources WHERE book_id IN (SELECT id FROM shelf_books WHERE edition_id=$1::uuid)`, edition)
		exec(`DELETE FROM shelf_books WHERE edition_id=$1::uuid`, edition)
	}()
	pref := "/api/v1/personal/collections/" + series
	detail := func() string { return check("GET", "/api/v1/shelf/"+series, "", 200).Body.String() }
	if v := detail(); !strings.Contains(v, `"prefer_collections":false`) || strings.Contains(v, `"collection_links":{}`) || !strings.Contains(v, "缺第 12 卷") {
		t.Fatal(v)
	}
	check("PUT", pref, "", 204)
	if !strings.Contains(detail(), `"prefer_collections":true`) {
		t.Fatal("preference missing")
	}
	exec(`UPDATE sources SET page_count=10 WHERE root_id=$1::uuid AND relative_path='gap-fixture-1–11'`, root)
	if !strings.Contains(detail(), `"collection_links":{}`) {
		t.Fatal("short pack hid a single")
	}
	check("DELETE", pref, "", 204)
	path := "/api/v1/personal/follows/" + series + "/gaps"
	download := "/api/v1/pt/items/" + item + "/download"
	body := strings.Replace(preview, "{", `{"gap":true,`, 1)
	if v := check("GET", path, "", 200).Body.String(); !strings.Contains(v, `"fills":"12"`) {
		t.Fatal(v)
	}
	check("POST", download, body, 200)
	exec(`WITH alt AS (INSERT INTO pt_items(feed_id,external_key,title,download_url) SELECT feed_id,'gap-alt','PT Fixture Comic Vol.12 [简体]',download_url FROM pt_items WHERE id=$1::uuid RETURNING id),job AS (INSERT INTO pt_downloads(item_id,downloader_url,download_url,save_path) SELECT id,'test','test','test' FROM alt RETURNING id) INSERT INTO pt_download_requests(download_id,user_id) SELECT job.id,f.user_id FROM job,series_follows f WHERE series_id=$2::uuid`, item, series)
	if v := check("GET", path, "", 200).Body.String(); v != "[]" {
		t.Fatal("already requested alternate still offered", v)
	}
	check("POST", download, body, 409)
	check("POST", download, preview, 409)
	exec(`DELETE FROM pt_downloads WHERE item_id IN (SELECT id FROM pt_items WHERE external_key='gap-alt')`)
	exec(`DELETE FROM pt_items WHERE external_key='gap-alt'`)
	exec(`UPDATE sources SET missing=false WHERE root_id=$1::uuid AND relative_path='gap-fixture-12'`, root)
	check("POST", download, strings.Replace(body, "false", "true", 1), 409)
	if v := check("GET", path, "", 200).Body.String(); v != "[]" {
		t.Fatal(v)
	}
}
