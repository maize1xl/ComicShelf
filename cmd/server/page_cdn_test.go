package main

import (
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"testing"
)

func TestPageTicketScope(t *testing.T) {
	login := []byte("session")
	sig := pageTicket("secret", login, "a/2", 100)
	if !validPageTicket(sig, "secret", login, "a/2", 99) || validPageTicket(sig, "secret", login, "a/2", 100) || validPageTicket(sig, "secret", []byte("other"), "a/2", 99) || validPageTicket(sig, "secret", login, "a/3", 99) || validPageTicket(sig, "secret", login, "b/2", 99) {
		t.Fatal("ticket scope or expiration")
	}
}

func testSignedPages(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder, id string) {
	var book string
	if err := p.QueryRow(t.Context(), `SELECT book_id::text FROM sources WHERE id=$1::uuid`, id).Scan(&book); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/settings/cdn"
	check("PUT", path, `{"revision":2,"page_enabled":true}`, 200)
	var m struct {
		Ticket string `json:"page_ticket"`
	}
	if json.Unmarshal(check("GET", "/api/v1/books/"+book+"/reader", "", 200).Body.Bytes(), &m) != nil || m.Ticket == "" {
		t.Fatal("missing ticket")
	}
	url := "/api/v1/sources/" + id + "/pages/1?cs_ticket=" + m.Ticket
	w := check("GET", url, "", 200)
	if w.Header().Get("X-ComicShelf-Page-Verified") != "1" || w.Header().Get("CDN-Cache-Control") != "no-store" {
		t.Fatal("missing page protection")
	}
	check("GET", url+"x", "", 403)
	check("PUT", path, `{"revision":3}`, 200)
	check("GET", url, "", 403)
	check("GET", "/api/v1/sources/"+id+"/pages/1", "", 200)
}
