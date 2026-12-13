package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testLibraries(t *testing.T, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "书架")
	if e := os.MkdirAll(filepath.Join(dir, "漫画"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"1.jpg", "2.jpg"} {
		if e := os.WriteFile(filepath.Join(dir, "漫画", n), []byte("readonly"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	const base = "/api/v1/libraries"
	add := func(p string, code int) {
		b, _ := json.Marshal(map[string]string{"name": "测试书架", "path": p})
		check("POST", base, string(b), code)
	}
	add(dir, 204)
	add(dir, 409)
	add(filepath.Join(dir, "漫画"), 409)
	type root struct {
		ID, Status string
		Total      int
	}
	get := func() root {
		var items []root
		w := check("GET", base, "", 200)
		if json.Unmarshal(w.Body.Bytes(), &items) != nil || len(items) != 1 {
			t.Fatal(w.Body.String())
		}
		return items[0]
	}
	link := base + "/" + get().ID
	scan := func(want string) string {
		check("POST", link+"/scan", "{}", 202)
		deadline := time.Now().Add(5 * time.Second)
		for {
			r := get()
			if r.Status != "running" && r.Status != "queued" {
				if r.Status != want || r.Total != 1 {
					t.Fatal(r, want)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("scan timeout")
			}
			time.Sleep(15 * time.Millisecond)
		}
		var items []struct {
			ID      string
			Pages   int
			Missing bool
		}
		w := check("GET", link+"/sources", "", 200)
		if json.Unmarshal(w.Body.Bytes(), &items) != nil || len(items) != 1 || items[0].Pages != 2 || items[0].Missing || items[0].ID == "" {
			t.Fatal(w.Body.String())
		}
		return items[0].ID
	}
	first := filepath.Join(dir, "漫画", "1.jpg")
	writeCover := func(v uint8) {
		img := image.NewGray(image.Rect(0, 0, 20, 30))
		img.SetGray(0, 0, color.Gray{Y: v})
		for i := range img.Pix {
			img.Pix[i] = v
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(first, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeCover(0)
	id := scan("ready")
	cover := func() []byte {
		w := check("GET", "/api/v1/sources/"+id+"/cover", "", 200)
		if w.Header().Get("X-ComicShelf-Resource") != "cover" || w.Header().Get("CDN-Cache-Control") != "no-store" || w.Header().Get("Cache-Control") != "private, no-cache" {
			t.Fatal("incorrect cover cache policy")
		}
		if w.Header().Get("Content-Type") != "image/webp" {
			t.Fatal("content type")
		}
		return w.Body.Bytes()
	}
	before := cover()
	w := check("GET", link+"/catalog", "", 200)
	if !bytes.Contains(w.Body.Bytes(), []byte("漫画")) {
		t.Fatal(w.Body.String())
	}
	edit := "/api/v1/sources/" + id + "/metadata"
	body := `{"version":0,"meta":{"title":"人工校订","kind":"卷","number":"1"}}`
	check("PUT", edit, body, 200)
	check("PUT", edit, body, 409)
	page := "/api/v1/sources/" + id + "/pages/"
	check("GET", page+"0", "", 400)
	check("GET", page+"3", "", 404)
	if check("GET", page+"1", "", 200).Header().Get("X-Image-Cache") != "miss" || check("GET", page+"1", "", 200).Header().Get("X-Image-Cache") != "memory" {
		t.Fatal("page cache")
	}
	writeCover(255)
	if !bytes.Equal(before, cover()) {
		t.Fatal("cache miss")
	}
	if scan("ready") != id {
		t.Fatal("duplicate")
	}
	if bytes.Equal(before, cover()) {
		t.Fatal("stale cover after rescan")
	}
	if e := os.Rename(dir, dir+"-offline"); e != nil {
		t.Fatal(e)
	}
	if scan("offline") != id {
		t.Fatal("lost offline source")
	}
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if scan("empty") != id {
		t.Fatal("lost unmounted source")
	}
	if e := os.Rename(dir, dir+"-empty"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(dir+"-offline", dir); e != nil {
		t.Fatal(e)
	}
	if scan("ready") != id {
		t.Fatal("lost restored source")
	}
	b, e := os.ReadFile(filepath.Join(dir, "漫画", "2.jpg"))
	if e != nil || string(b) != "readonly" {
		t.Fatal("changed source")
	}
	if e := os.Rename(filepath.Join(dir, "漫画"), filepath.Join(dir, "改名")); e != nil {
		t.Fatal(e)
	}
	if scan("ready") != id {
		t.Fatal("identity changed on move")
	}
	if !bytes.Contains(check("GET", link+"/catalog", "", 200).Body.Bytes(), []byte("人工校订")) {
		t.Fatal("override lost")
	}
	check("PUT", edit, `{"version":1,"reset":true}`, 200)
	if !bytes.Contains(check("GET", link+"/catalog", "", 200).Body.Bytes(), []byte("改名")) {
		t.Fatal("reset failed")
	}
}
