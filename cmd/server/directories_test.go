package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectories(t *testing.T) {
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"漫画 10", "漫画 2", ".hidden"} {
		if e := os.Mkdir(filepath.Join(base, name), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(base, "book.cbz"), []byte("test"), 0600); e != nil {
		t.Fatal(e)
	}
	r := gin.New()
	r.GET("/dir", directories)
	type listing struct {
		Path, Parent string
		Selectable   bool
		Children     []folder
	}
	get := func(p string, status int) listing {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/dir?path="+url.QueryEscape(p), nil))
		var l listing
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &l) != nil {
			t.Fatalf("%s %d %s", p, w.Code, w.Body.String())
		}
		return l
	}
	if get("", 200).Selectable {
		t.Fatal("selectable root")
	}
	get("../", 400)
	get(filepath.Join(base, "missing"), 403)
	l := get(base, 200)
	if len(l.Children) != 2 || l.Children[0].Name != "漫画 2" || !l.Selectable {
		t.Fatal(l)
	}
	child := get(l.Children[0].Path, 200)
	if child.Parent != base || len(child.Children) != 0 || !child.Selectable {
		t.Fatal(child)
	}
}
