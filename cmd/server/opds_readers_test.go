package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image/jpeg"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testOPDSReader(t *testing.T, call func(string, string, string, string, int) *httptest.ResponseRecorder, pass, root, series, book, komga string) {
	t.Helper()
	get := func(path string) *httptest.ResponseRecorder { t.Helper(); return call("GET", path, "", pass, 200) }
	prefix := "/opds/books/" + book
	progression := prefix + "/progression"
	for path, mime := range map[string]string{opdsAtom: opdsNav, opdsJSON: opdsJSONType, prefix + "/manifest": divinaType, prefix + "/pages/0?cs_static=page": "image/jpeg", prefix + "/cover": "image/jpeg"} {
		call("HEAD", path, "", "", 401)
		if got := call("HEAD", path, "", pass, 200).Header().Get("Content-Type"); got != mime {
			t.Fatalf("HEAD %s: %s", path, got)
		}
	}
	call("HEAD", prefix+"/pages/2", "", pass, 404)
	for _, path := range []string{opdsAtom, opdsJSON, "/opds", "/api/v1/opds"} {
		call("GET", path, "", "", 401)
		call("GET", path, "", "wrong-password", 401)
		call("GET", path, "", "cookie", 401)
	}
	for _, base := range []string{opdsAtom, opdsJSON} {
		for path, expected := range map[string]string{base: "root=" + root, base + "?root=" + root: "series=" + series, base + "?series=" + series: book, base + "?query=Reader": book} {
			w := get(path)
			if !strings.Contains(w.Body.String(), expected) {
				t.Fatal(path, w.Body.String())
			}
			if base == opdsJSON && (!json.Valid(w.Body.Bytes()) || w.Header().Get("Content-Type") != opdsJSONType) {
				t.Fatal("invalid JSON catalog")
			}
		}
	}
	if !strings.Contains(get("/api/v1/opds").Body.String(), book) {
		t.Fatal("legacy account login")
	}
	get("/opds/search")
	get(prefix + "/cover")
	m := get(prefix + "/manifest")
	var manifest struct{ ReadingOrder []struct{ Href string } }
	if json.Unmarshal(m.Body.Bytes(), &manifest) != nil || len(manifest.ReadingOrder) != 2 {
		t.Fatal(m.Body.String())
	}
	for _, page := range manifest.ReadingOrder {
		w := get(page.Href)
		if _, err := jpeg.Decode(w.Body); err != nil || w.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatal("JPEG page", err)
		}
	}
	call("GET", prefix+"/pages/2", "", pass, 404)
	if get(progression).Body.Len() != 0 {
		t.Fatal("prefetch wrote progress")
	}
	payload := func(when time.Time) string {
		return fmt.Sprintf(`{"modified":%q,"device":{"id":"urn:comicshelf:test","name":"Reader"},"progression":0.5,"references":["#page=2"]}`, when.UTC().Format(time.RFC3339Nano))
	}
	call("PUT", progression, payload(time.Now()), pass, 201)
	if !strings.Contains(get(komga).Body.String(), `"page":2`) {
		t.Fatal("progress not shared")
	}
	call("PUT", progression, payload(time.Now().Add(-time.Hour)), pass, 409)
	fractionOnly := strings.Replace(payload(time.Now()), `,"references":["#page=2"]`, "", 1)
	if !strings.Contains(call("PUT", progression, fractionOnly, pass, 200).Body.String(), "#page=2") {
		t.Fatal("fraction did not round trip")
	}
	call("PUT", progression, strings.Replace(fractionOnly, `"progression":0.5`, `"progression":1.5`, 1), pass, 400)
	var feed struct {
		Entries []struct {
			Links []struct {
				Href  string `xml:"href,attr"`
				Count int    `xml:"http://vaemendis.net/opds-pse/ns count,attr"`
				Last  int    `xml:"http://vaemendis.net/opds-pse/ns lastRead,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	body := get(opdsAtom + "?series=" + series).Body.Bytes()
	if err := xml.Unmarshal(body, &feed); err != nil || len(feed.Entries) != 1 {
		t.Fatal(err, string(body))
	}
	found := false
	for _, link := range feed.Entries[0].Links {
		if link.Count == 2 && link.Last == 2 && strings.Contains(link.Href, "{pageNumber}") {
			found = true
		}
	}
	if !found {
		t.Fatal(string(body))
	}
	call("PATCH", komga+"/read-progress", `{"completed":true}`, pass, 204)
	if !strings.Contains(get(progression).Body.String(), `"progression":1`) {
		t.Fatal("Komga progress missing")
	}
}
