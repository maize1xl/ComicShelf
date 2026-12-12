package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeBackground(t *testing.T) {
	raw := avatarFixture(t)
	out, err := normalizeBackground(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "png" || cfg.Width != 80 || cfg.Height != 40 {
		t.Fatal("small background distorted")
	}
	for _, bad := range [][]byte{nil, []byte(`<svg onload="alert(1)"></svg>`), raw[:len(raw)/2], make([]byte, (8<<20)+1)} {
		if _, err := normalizeBackground(bad); err == nil {
			t.Fatal("invalid background accepted")
		}
	}
	for _, size := range []image.Point{{3000, 1500}, {8193, 1}, {4001, 4000}} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, size.X, size.Y))); err != nil {
			t.Fatal(err)
		}
		out, err := normalizeBackground(b.Bytes())
		if size.X == 3000 {
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, _ := image.DecodeConfig(bytes.NewReader(out))
			if cfg.Width != 2560 || cfg.Height != 1280 {
				t.Fatal("aspect ratio changed")
			}
		} else if err == nil {
			t.Fatal("image budget bypassed")
		}
	}
	for _, path := range []string{"/appearance/background", "/appearance/background/image", "/settings/background"} {
		for _, method := range []string{"GET", "PUT"} {
			if requiredTokenScope(path, method) != "" {
				t.Fatal("background exposed to bearer token")
			}
		}
	}
}

func testBackground(t *testing.T, call func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	const metadata = "/api/v1/appearance/background"
	const endpoint = "/api/v1/settings/background"
	get := func(revision int64, custom bool) {
		t.Helper()
		w := call("GET", metadata, "", 200)
		var v struct {
			Revision int64 `json:"revision"`
			Custom   bool  `json:"custom"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Revision != revision || v.Custom != custom {
			t.Fatalf("unexpected background state %s", w.Body.String())
		}
	}
	get(1, false)
	call("GET", metadata+"/image", "", 404)
	payload := func(revision int64) string {
		b, _ := json.Marshal(map[string]any{"image": base64.StdEncoding.EncodeToString(avatarFixture(t)), "revision": revision})
		// Exercise the route-specific body limit above the normal 8KiB budget.
		return string(b) + strings.Repeat(" ", 9000)
	}
	call("PUT", endpoint, payload(1), 200)
	get(2, true)
	w := call("GET", metadata+"/image", "", 200)
	if w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("background response policy")
	}
	first := append([]byte(nil), w.Body.Bytes()...)
	call("PUT", endpoint, `{"image":"invalid","revision":2}`, 400)
	call("PUT", endpoint, `{"remove":true,"image":"bad","revision":2}`, 400)
	call("PUT", endpoint, payload(1), 409)
	if !bytes.Equal(first, call("GET", metadata+"/image", "", 200).Body.Bytes()) {
		t.Fatal("failed update changed background")
	}
	call("PUT", endpoint, payload(2), 200)
	get(3, true)
	call("PUT", endpoint, `{"remove":true,"revision":3}`, 200)
	get(4, false)
	call("GET", metadata+"/image", "", 404)
	call("PUT", endpoint, payload(1), 409)
	call("PUT", endpoint, payload(4), 200)
	get(5, true)
	call("PUT", endpoint, `{"opacity":-1,"revision":5}`, 400)
	call("PUT", endpoint, `{"opacity":101,"revision":5}`, 400)
	call("PUT", endpoint, `{"opacity":0,"revision":5}`, 200)
	get(6, true)
	if !bytes.Equal(first, call("GET", metadata+"/image", "", 200).Body.Bytes()) {
		t.Fatal("opacity update changed image")
	}
	if !strings.Contains(call("GET", metadata, "", 200).Body.String(), `"opacity":0`) {
		t.Fatal("zero opacity lost")
	}
	call("PUT", endpoint, `{"opacity":100,"revision":5}`, 409)
	call("PUT", endpoint, `{"opacity":100,"revision":6}`, 200)
	call("PUT", endpoint, `{"remove":true,"revision":7}`, 200)
	if !strings.Contains(call("GET", metadata, "", 200).Body.String(), `"opacity":35`) {
		t.Fatal("default opacity not restored")
	}
	call("PUT", endpoint, payload(8), 200)
	get(9, true)
	t.Log("PASS background upload, replacement, restore, stale revision, opacity boundaries and image preservation")
}
