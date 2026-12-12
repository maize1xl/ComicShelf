package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type bearerRoundTripper struct{ token string }

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Header = r.Header.Clone()
	c.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(c)
}
func testOpenAccess(t *testing.T, p *pgxpool.Pool, admin func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var root, source, book, series, hiddenSource, hiddenSeries, hiddenRoot string
	must(p.QueryRow(ctx, `SELECT s.root_id::text,s.id::text,s.book_id::text,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.relative_path='Book'`).Scan(&root, &source, &book, &series))
	must(p.QueryRow(ctx, `SELECT s.root_id::text,s.id::text,e.series_id::text FROM sources s JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id WHERE s.root_id<>$1::uuid LIMIT 1`, root).Scan(&hiddenRoot, &hiddenSource, &hiddenSeries))
	configure := func(apiOn, mcpOn, writes bool) {
		var rev int64
		must(p.QueryRow(ctx, `SELECT revision FROM integration_settings`).Scan(&rev))
		admin("PUT", "/api/v1/integrations", jsonText(map[string]any{"api_enabled": apiOn, "mcp_enabled": mcpOn, "write_enabled": writes, "revision": rev}), 204)
	}
	mint := func(scopes []string) (string, string) {
		w := admin("POST", "/api/v1/account/tokens", jsonText(map[string]any{"name": "open-access-test", "days": 1, "scopes": scopes, "roots": []string{root}}), 201)
		var v struct{ ID, Token string }
		must(json.Unmarshal(w.Body.Bytes(), &v))
		return v.ID, v.Token
	}
	id, token := mint([]string{"library:read", "reader:read", "personal:read"})
	handler := router(p, "")
	call := func(secret, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1/api/v1"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-ComicShelf", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, w.Code, want)
		}
		return w
	}
	call(token, "GET", "/shelf", "", 403)
	call(token, "GET", "/opds", "", 403)
	configure(true, true, false)
	testOPDS(t, p, handler, root, book, hiddenSource, token, mint)
	if strings.Contains(admin("GET", "/api/v1/account/tokens", "", 200).Body.String(), token) {
		t.Fatal("token leaked in list")
	}
	var safe bool
	must(p.QueryRow(ctx, `SELECT digest=$2 AND prefix<>$3 FROM api_tokens WHERE id=$1::uuid`, id, digest(token), token).Scan(&safe))
	if !safe {
		t.Fatal("plaintext stored")
	}
	call(token, "GET", "/shelf", "", 200)
	imageResponse := call(token, "GET", "/sources/"+source+"/pages/1", "", 200)
	conditional := httptest.NewRequest("GET", "http://127.0.0.1/api/v1/sources/"+source+"/pages/1", nil)
	conditional.RemoteAddr = "127.0.0.1:12345"
	conditional.Header.Set("Authorization", "Bearer "+token)
	conditional.Header.Set("If-None-Match", imageResponse.Header().Get("ETag"))
	cachedResponse := httptest.NewRecorder()
	handler.ServeHTTP(cachedResponse, conditional)
	if cachedResponse.Code != 304 || cachedResponse.Body.Len() != 0 {
		t.Fatal("conditional image response", cachedResponse.Code)
	}
	call(token, "GET", "/shelf/"+hiddenSeries, "", 404)
	call(token, "GET", "/sources/"+hiddenSource+"/pages/1", "", 404)
	for _, path := range []string{"/settings", "/directories", "/users", "/sso", "/integrations", "/account/tokens", "/account/avatar"} {
		call(token, "GET", path, "", 403)
	}
	call(token, "PUT", "/personal/favorites/"+series, `{"favorite":true}`, 403)
	admin("POST", "/api/v1/account/tokens", jsonText(map[string]any{"name": "bad", "days": 1, "scopes": []string{"admin:*"}, "roots": []string{root}}), 400)
	srv := httptest.NewServer(handler)
	defer srv.Close()
	connect := func(secret string) *mcp.ClientSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "ComicShelf-validation", Version: "1"}, nil)
		session, e := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerRoundTripper{secret}}}, nil)
		must(e)
		return session
	}
	session := connect(token)
	defer session.Close()
	tools, e := session.ListTools(ctx, nil)
	must(e)
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	if !names["search_comics"] || !names["get_reader"] || names["set_favorite"] || names["start_scan"] {
		t.Fatal("tool visibility")
	}
	invoke := func(s *mcp.ClientSession, name string, args any, ok bool) *mcp.CallToolResult {
		t.Helper()
		v, e := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if ok {
			must(e)
			if v.IsError {
				t.Fatal("tool failed", name)
			}
		} else if e == nil && !v.IsError {
			t.Fatal("forbidden tool succeeded", name)
		}
		return v
	}
	invoke(session, "search_comics", map[string]any{"query": "", "page": 1}, true)
	invoke(session, "get_series", map[string]any{"id": series}, true)
	invoke(session, "get_reader", map[string]any{"id": book}, true)
	image := invoke(session, "read_page", map[string]any{"id": source, "page": 1}, true)
	if len(image.Content) != 1 {
		t.Fatal("image content")
	}
	if _, ok := image.Content[0].(*mcp.ImageContent); !ok {
		t.Fatal("image type")
	}
	invoke(session, "get_series", map[string]any{"id": hiddenSeries}, false)
	invoke(session, "get_series", map[string]any{"id": "../../settings"}, false)
	resources, e := session.ListResources(ctx, nil)
	must(e)
	if len(resources.Resources) != 1 {
		t.Fatal("resource discovery")
	}
	_, e = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "comicshelf://series/" + series})
	must(e)
	if _, e = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "comicshelf://series/" + hiddenSeries}); e == nil {
		t.Fatal("resource escape")
	}
	prompts, e := session.ListPrompts(ctx, nil)
	must(e)
	if len(prompts.Prompts) != 1 {
		t.Fatal("prompt discovery")
	}
	_, e = session.GetPrompt(ctx, &mcp.GetPromptParams{Name: "organize_library"})
	must(e)
	_, writeToken := mint([]string{"library:read", "personal:write", "tasks:read", "scan:write"})
	writeSession := connect(writeToken)
	defer writeSession.Close()
	invoke(writeSession, "set_favorite", map[string]any{"id": series, "favorite": true, "confirm": true}, false)
	configure(true, true, true)
	var favCount int
	must(p.QueryRow(ctx, `SELECT count(*) FROM personal_favorites WHERE series_id=$1::uuid`, series).Scan(&favCount))
	invoke(writeSession, "set_favorite", map[string]any{"id": series, "favorite": true}, true)
	var after int
	must(p.QueryRow(ctx, `SELECT count(*) FROM personal_favorites WHERE series_id=$1::uuid`, series).Scan(&after))
	if after != favCount {
		t.Fatal("preview wrote data")
	}
	invoke(writeSession, "set_favorite", map[string]any{"id": series, "favorite": true, "confirm": true}, true)
	invoke(writeSession, "set_favorite", map[string]any{"id": series, "favorite": false, "confirm": true}, true)
	invoke(writeSession, "start_scan", map[string]any{"id": root, "confirm": true}, true)
	invoke(writeSession, "start_scan", map[string]any{"id": hiddenRoot, "confirm": true}, false)
	configure(false, true, false)
	call(token, "GET", "/shelf", "", 403)
	invoke(session, "search_comics", map[string]any{}, true)
	configure(true, false, false)
	if _, e = session.ListTools(ctx, nil); e == nil {
		t.Fatal("disabled MCP session accepted")
	}
	call(token, "GET", "/shelf", "", 200)
	configure(true, true, false)
	admin("POST", "/api/v1/account/tokens/"+id+"/revoke", "{}", 204)
	call(token, "GET", "/shelf", "", 401)
	if _, e = session.ListTools(ctx, nil); e == nil {
		t.Fatal("revoked MCP session accepted")
	}
	expiredID, expired := mint([]string{"library:read"})
	_, e = p.Exec(ctx, `UPDATE api_tokens SET expires_at=now()-interval '1 second' WHERE id=$1::uuid`, expiredID)
	must(e)
	call(expired, "GET", "/shelf", "", 401)
	// Reader token restrictions follow live grants, independent of the token's original root selection.
	var uid string
	must(p.QueryRow(ctx, `INSERT INTO users(username,password_hash,role) VALUES($1,'!','reader') RETURNING id::text`, "open_"+rand.Text()).Scan(&uid))
	_, e = p.Exec(ctx, `INSERT INTO user_library_access(user_id,root_id) VALUES($1::uuid,$2::uuid)`, uid, root)
	must(e)
	readerSecret := "cs_" + rand.Text()
	var rid string
	must(p.QueryRow(ctx, `INSERT INTO api_tokens(user_id,name,digest,prefix,scopes,expires_at) VALUES($1::uuid,'reader',$2,'cs_test',ARRAY['library:read','scan:write','tasks:read'],now()+interval '1 hour') RETURNING id::text`, uid, digest(readerSecret)).Scan(&rid))
	_, e = p.Exec(ctx, `INSERT INTO api_token_roots VALUES($1::uuid,$2::uuid)`, rid, root)
	must(e)
	call(readerSecret, "GET", "/shelf/"+series, "", 200)
	call(readerSecret, "GET", "/tasks", "", 403)
	configure(true, true, true)
	call(readerSecret, "POST", "/libraries/"+root+"/scan", "{}", 403)
	_, e = p.Exec(ctx, `DELETE FROM user_library_access WHERE user_id=$1::uuid`, uid)
	must(e)
	call(readerSecret, "GET", "/shelf/"+series, "", 404)
	_, e = p.Exec(ctx, `UPDATE users SET enabled=false WHERE id=$1::uuid`, uid)
	must(e)
	call(readerSecret, "GET", "/shelf", "", 401)
	// Cross-origin MCP and non-local cleartext requests are rejected.
	r := httptest.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+writeToken)
	r.Header.Set("Origin", "https://untrusted.example")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin MCP")
	}
	r = httptest.NewRequest("GET", "http://127.0.0.1/api/v1/shelf", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Authorization", "Bearer "+writeToken)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("remote cleartext accepted")
	}
	var spec map[string]any
	must(json.Unmarshal(admin("GET", "/api/v1/openapi.json", "", 200).Body.Bytes(), &spec))
	paths := spec["paths"].(map[string]any)
	if paths["/shelf"] == nil || paths["/users"] != nil {
		t.Fatal("OpenAPI surface")
	}
	configure(false, false, false)
	t.Log("PASS open access: official SDK discovery/calls/resources/prompts/image, preview/write controls, admin-token root restriction, role/grant intersection, expiry/revoke, live module shutdown, origin/transport, digest-only storage and OpenAPI")
}
