package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"testing"
)

func avatarFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x * 3), B: 150, A: 255})
		}
	}
	var b bytes.Buffer
	if e := png.Encode(&b, img); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestNormalizeAvatar(t *testing.T) {
	raw := avatarFixture(t)
	out, e := normalizeAvatar(raw)
	if e != nil {
		t.Fatal(e)
	}
	c, f, e := image.DecodeConfig(bytes.NewReader(out))
	if e != nil || f != "png" || c.Width != 256 || c.Height != 256 {
		t.Fatal("avatar must be normalized to 256px PNG")
	}
	for _, bad := range [][]byte{nil, []byte(`<svg onload="alert(1)"></svg>`), raw[:len(raw)/2], make([]byte, (2<<20)+1)} {
		if _, e := normalizeAvatar(bad); e == nil {
			t.Fatal("invalid avatar accepted")
		}
	}
	large := image.NewGray(image.Rect(0, 0, 2001, 2000))
	var b bytes.Buffer
	_ = png.Encode(&b, large)
	if _, e := normalizeAvatar(b.Bytes()); e == nil {
		t.Fatal("pixel budget bypassed")
	}
}
func testAvatar(t *testing.T, call func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	call("GET", "/account/avatar", "", 404)
	payload, _ := json.Marshal(map[string]any{"image": base64.StdEncoding.EncodeToString(avatarFixture(t)), "user_id": "00000000-0000-0000-0000-000000000001"})
	w := call("PUT", "/account/avatar", string(payload), 200)
	var result map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	if len(result["avatar_version"]) != 64 {
		t.Fatal("missing avatar version")
	}
	w = call("GET", "/account/avatar", "", 200)
	if w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("avatar response policy")
	}
	call("PUT", "/account/avatar", `{"image":"not base64"}`, 400)
	call("GET", "/account/avatar", "", 200)
	call("PUT", "/account/avatar", `{"remove":true}`, 200)
	call("GET", "/account/avatar", "", 404)
	call("PUT", "/account/avatar", string(payload), 200)
}
