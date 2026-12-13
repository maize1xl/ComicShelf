package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func testAIQueue(t *testing.T, p *pgxpool.Pool, existing string, calls *atomic.Int32) {
	t.Helper()
	ctx := context.Background()
	worker := api{pool: p}
	before := calls.Load()
	worker.aiTick(ctx)
	if calls.Load() != before {
		t.Fatal("existing series checked automatically")
	}
	var first, second string
	insert := `INSERT INTO shelf_series(root_id,match_key,title) SELECT root_id,$2,$2 FROM shelf_series WHERE id=$1::uuid RETURNING id::text`
	for _, pair := range []struct {
		name string
		id   *string
	}{{"queue-one", &first}, {"queue-two", &second}} {
		if e := p.QueryRow(ctx, insert, existing, pair.name).Scan(pair.id); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 3; i++ {
		if _, e := p.Exec(ctx, `UPDATE ai_settings SET next_run=now(), search_url=CASE WHEN $1 THEN search_url||'/invalid' ELSE replace(search_url,'/invalid','') END`, i == 0); e != nil {
			t.Fatal(e)
		}
		worker.aiTick(ctx)
	}
	var paused, processed bool
	if e := p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM ai_retries WHERE series_id=$1::uuid AND retry_at>now()),EXISTS(SELECT FROM metadata_suggestions WHERE series_id=$2::uuid AND source='ai' AND state='pending')`, first, second).Scan(&paused, &processed); e != nil || !paused || !processed {
		t.Fatalf("queue retry %t processed %t: %v", paused, processed, e)
	}
	if calls.Load() != before+3 {
		t.Fatal("unexpected network call from empty or delayed queue")
	}
	if _, err := p.Exec(ctx, `UPDATE shelf_series SET author='测试作者' WHERE id=$1::uuid`, first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(ctx, `UPDATE ai_settings SET auto_adult=true,next_run=now(); UPDATE ai_retries SET retry_at=now()`); err != nil {
		t.Fatal(err)
	}
	worker.aiTick(ctx)
	var applied bool
	if err := p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM series_metadata m JOIN metadata_suggestions s USING(series_id) WHERE m.series_id=$1::uuid AND m.rating='adult' AND NOT m.manual_confirmed AND s.state='auto_adult')`, first).Scan(&applied); err != nil || !applied {
		t.Fatalf("missing auto rating: %v", err)
	}
	if _, err := p.Exec(ctx, `UPDATE series_metadata SET manual_confirmed=true,rating='general',revision=revision+1 WHERE series_id=$1::uuid`, first); err != nil {
		t.Fatal(err)
	}
	cfg, err := worker.aiSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.aiCheck(ctx, cfg, first); err != nil {
		t.Fatal(err)
	}
	if err = p.QueryRow(ctx, `SELECT manual_confirmed AND rating='general' FROM series_metadata WHERE series_id=$1::uuid`, first).Scan(&applied); err != nil || !applied {
		t.Fatal("manual rating overwritten")
	}
	if err = worker.aiCheck(ctx, cfg, second); err != nil {
		t.Fatal(err)
	}
	if err = p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM series_metadata WHERE series_id=$1::uuid AND rating='adult')`, second).Scan(&applied); err != nil || applied {
		t.Fatal("weak evidence automatically applied")
	}
}

func testServices(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Chdir(t.TempDir())
	ctx := context.Background()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/v1/models" {
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-model-key" {
				t.Error("invalid model discovery request")
			}
			fmt.Fprint(w, `{"data":[{"id":"z"},{"id":" a "},{"id":"a"},{"id":""},{"id":"fixture-model-key"}]}`)
			return
		}
		if r.URL.Path == "/public/models" {
			if r.Header.Get("Authorization") != "" {
				t.Error("unexpected stored key")
			}
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		if r.URL.Path == "/draft/chat/completions" {
			var req struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "draft" || r.Header.Get("Authorization") != "Bearer draft-key" {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"OK"}}]}`)
			return
		}
		if r.URL.Path == "/search/invalid" {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/search" {
			if r.Header.Get("Authorization") != "" {
				t.Error("key leaked to search")
			}
			if strings.Contains(r.URL.Query().Get("q"), "queue-one") {
				fmt.Fprint(w, `{"results":[{"url":"https://example.test/book","title":"queue-one","content":"作者：测试作者\n年龄分级：18+"}]}`)
				return
			}
			fmt.Fprint(w, `{"results":[{"url":"https://example.test/book","title":"fixture","content":"publisher rating"}]}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture-model-key" || r.URL.Path != "/v1/chat/completions" {
			t.Error("unexpected model request")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"rating\":\"adult\",\"reason\":\"fixture\",\"citations\":[1]}"}}]}`)
	}))
	defer srv.Close()
	const api = "/api/v1/"
	check("POST", api+"ai/test", `{}`, 409)
	if calls.Load() != 0 {
		t.Fatal("disabled AI network request")
	}
	settings := fmt.Sprintf(`{"revision":1,"enabled":true,"auto_check":true,"endpoint":%q,"model":"sample","key":"fixture-model-key","search_url":%q}`, srv.URL+"/v1", srv.URL+"/search")
	draft := fmt.Sprintf(`{"endpoint":%q,"model":"draft","key":"draft-key"}`, srv.URL+"/draft/")
	check("POST", api+"ai/model-test", draft, 204)
	check("POST", api+"ai/model-test", strings.Replace(draft, "draft-key", "bad", 1), 502)
	check("PUT", api+"ai/settings", settings, 204)
	stored := fmt.Sprintf(`{"endpoint":%q,"revision":2,"model":"sample"}`, srv.URL+"/v1")
	if got := check("POST", api+"ai/models", stored, 200).Body.String(); got != `["a","z"]` {
		t.Fatal("invalid model list", got)
	}
	check("POST", api+"ai/model-test", stored, 204)
	check("POST", api+"ai/models", strings.Replace(stored, `"revision":2`, `"revision":1`, 1), 409)
	changed := strings.Replace(stored, "/v1", "/public", 1)
	beforeProbe := calls.Load()
	check("POST", api+"ai/models", changed, 400)
	if calls.Load() != beforeProbe {
		t.Fatal("unexpected request to changed endpoint")
	}
	if check("POST", api+"ai/models", strings.Replace(changed, "{", `{"clear_key":true,`, 1), 200).Body.String() != "[]" {
		t.Fatal("empty list")
	}
	check("POST", api+"ai/models", stored, 200)
	check("PUT", api+"ai/settings", settings, 409)
	if strings.Contains(check("GET", api+"ai/settings", "", 200).Body.String(), "fixture-model-key") {
		t.Fatal("model key leaked")
	}
	check("POST", api+"ai/test", `{}`, 204)
	var id string
	if e := p.QueryRow(ctx, `SELECT t.id::text FROM shelf_series t LEFT JOIN series_metadata m ON t.id=m.series_id WHERE m.series_id IS NULL AND t.merged_into IS NULL LIMIT 1`).Scan(&id); e != nil {
		t.Fatal(e)
	}
	check("POST", api+"ai/check/"+id, `{}`, 204)
	var results []struct {
		ID string `json:"id"`
	}
	if e := json.Unmarshal(check("GET", api+"ai/reviews", "", 200).Body.Bytes(), &results); e != nil || len(results) != 1 {
		t.Fatal("review missing")
	}
	path := api + "ai/reviews/" + results[0].ID
	check("PUT", path, `{"state":"accepted"}`, 204)
	check("PUT", path, `{"state":"accepted"}`, 409)
	if !strings.Contains(check("GET", api+"shelf/"+id+"/metadata", "", 200).Body.String(), `"rating":"adult"`) {
		t.Fatal("review did not persist")
	}
	check("POST", api+"ai/check/"+id, `{}`, 204)
	if e := json.Unmarshal(check("GET", api+"ai/reviews", "", 200).Body.Bytes(), &results); e != nil || len(results) != 2 {
		t.Fatal("second review missing")
	}
	check("PUT", api+"ai/reviews/"+results[0].ID, `{"state":"accepted"}`, 409)
	testAIQueue(t, p, id, &calls)
	var site string
	if e := p.QueryRow(ctx, `INSERT INTO pt_sites(name,origin,enabled) VALUES('fixture','https://pt.example.test',true) RETURNING id::text`).Scan(&site); e != nil {
		t.Fatal(e)
	}
	config := fmt.Sprintf(`{"enabled":true,"endpoint":"https://sync.example.test","sites":[%q],"user":"fixture-user","password":"fixture-pass","interval_minutes":30,"revision":1}`, site)
	check("PUT", api+"pt/cookie-config", config, 204)
	if strings.Contains(check("GET", api+"pt/cookie-config", "", 200).Body.String(), "fixture-") {
		t.Fatal("sync credentials leaked")
	}
	check("POST", api+"pt/cookie-config/sync", `{}`, 403)
	conn, e := p.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Release()
	if _, e = conn.Exec(ctx, `UPDATE pt_settings SET enabled=true`); e != nil {
		t.Fatal(e)
	}
	defer conn.Exec(ctx, `UPDATE pt_settings SET enabled=false`)
	payload := []byte(`{"cookie_data":{"fixture":[{"domain":"pt.example.test","name":"demo","value":"synthetic","path":"/rss"},{"domain":"other.test","name":"other","value":"skip","path":"/"},{"domain":"pt.example.test","name":"expired","value":"skip","path":"/","expirationDate":1}]}}`)
	padding := 16 - len(payload)%16
	payload = append(payload, bytes.Repeat([]byte{byte(padding)}, padding)...)
	hash := md5.Sum([]byte("fixture-user-fixture-pass"))
	block, _ := aes.NewCipher([]byte(hex.EncodeToString(hash[:])[:16]))
	cipher.NewCBCEncrypter(block, make([]byte, 16)).CryptBlocks(payload, payload)
	wire, _ := json.Marshal(map[string]string{"crypto_type": "aes-128-cbc-fixed", "encrypted": base64.StdEncoding.EncodeToString(payload)})
	if n, e := applyCloud(ctx, conn, wire, "fixture-user", "fixture-pass", false); e != nil || n != 1 {
		t.Fatalf("sync fixture: %d %v", n, e)
	}
	if _, e := applyCloud(ctx, conn, wire, "fixture-user", "wrong", false); e == nil {
		t.Fatal("invalid password accepted")
	}
	client := siteClient(ctx, conn, site)
	for raw, want := range map[string]int{"https://pt.example.test/rss": 1, "https://pt.example.test/private": 0, "http://pt.example.test/rss": 0, "https://other.test/rss": 0} {
		u, _ := url.Parse(raw)
		if len(client.Jar.Cookies(u)) != want {
			t.Fatal("site isolation failed")
		}
	}
}
