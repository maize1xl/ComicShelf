package main

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testHistory(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	const path = "/api/v1/operations/logs/history"
	check("PUT", path, `{"days":0}`, 400)
	check("PUT", path, `{"days":7}`, 204)
	check("GET", "/api/v1/operations/readers", "", 200)
	check("PUT", "/api/v1/operations/readers", `{"origin":"https://example.com/private"}`, 400)
	check("GET", "/api/v1/operations/scan?token=opaque-private", "", 200)
	var actor string
	if e := p.QueryRow(t.Context(), `SELECT id::text FROM users LIMIT 1`).Scan(&actor); e != nil {
		t.Fatal(e)
	}
	if e := writeEvents(p, []logEntry{{Category: "登录", Time: time.Now(), Msg: "测试事件", Level: "WARN", Actor: actor}, {Category: "系统", Time: time.Now().Add(-10 * 24 * time.Hour), Msg: "待清理事件", Level: "INFO"}}); e != nil {
		t.Fatal(e)
	}
	stop := startHistory(p)
	stop()
	text := check("GET", path+"?category=登录&level=WARN&q=测试&download=1", "", 200).Body.String()
	if !strings.Contains(text, "测试事件") || strings.Contains(text, "待清理事件") {
		t.Fatal("filter failed")
	}
	text = check("GET", path+"?download=1", "", 200).Body.String()
	if strings.Contains(text, "opaque-private") || strings.Contains(text, "待清理事件") || !strings.Contains(text, "ComicShelf 正在关闭") || !strings.Contains(text, "/komga/") {
		t.Fatal("event persistence, cleanup or privacy failure")
	}
	check("GET", path+"?from=bad", "", 400)
}
