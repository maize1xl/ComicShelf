package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLiveLogs(t *testing.T) {
	w := &logWindow{epoch: "test"}
	log := slog.New(slog.NewJSONHandler(w, nil))
	for i := range 302 {
		log.Info("资源库扫描进度", "files", i, "path", "secret.cbz", "note", "secret", "lease_token", "secret", "result", map[string]any{"pages": 2, "password": "secret"})
	}
	log.Error("secret")
	read := func(query string, token bool, want int) []logEntry {
		r := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(r)
		c.Set("role", "admin")
		c.Set("token", token)
		c.Request = httptest.NewRequest("GET", "/operations/logs?"+query, nil)
		w.serve(c)
		if r.Code != want || strings.Contains(r.Body.String(), "secret") || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("unsafe response")
		}
		var data struct{ Items []logEntry }
		if json.Unmarshal(r.Body.Bytes(), &data) != nil {
			t.Fatal("invalid response")
		}
		return data.Items
	}
	rows := read("", false, 200)
	if len(rows) != 300 || rows[0].ID != 3 || rows[299].Counts["files"] != 301 || rows[299].Counts["pages"] != 2 {
		t.Fatal("incorrect log window")
	}
	if len(read("epoch=test&after=301", false, 200)) != 1 || len(read("epoch=test&after=302", false, 200)) != 0 || len(read("epoch=old&after=302", false, 200)) != 300 {
		t.Fatal("cursor/reset")
	}
	read("", true, 403)
}
