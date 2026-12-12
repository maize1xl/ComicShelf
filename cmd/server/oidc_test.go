package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func testOIDC(t *testing.T, p *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	must(e)
	app := httptest.NewServer(router(p, ""))
	defer app.Close()
	type grant struct{ Nonce, Challenge, Mode string }
	codes := map[string]grant{}
	var mu sync.Mutex
	mode := "normal"
	var provider *httptest.Server
	jsonReply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			jsonReply(w, map[string]any{"issuer": provider.URL, "authorization_endpoint": provider.URL + "/auth", "token_endpoint": provider.URL + "/token", "jwks_uri": provider.URL + "/keys", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			jsonReply(w, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "mock", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()), "e": "AQAB"}}})
		case "/auth":
			q := r.URL.Query()
			if q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("state") == "" {
				http.Error(w, "missing PKCE/nonce/state", 400)
				return
			}
			code := rand.Text()
			mu.Lock()
			codes[code] = grant{q.Get("nonce"), q.Get("code_challenge"), mode}
			mu.Unlock()
			redirect, _ := url.Parse(q.Get("redirect_uri"))
			v := redirect.Query()
			v.Set("state", q.Get("state"))
			v.Set("code", code)
			redirect.RawQuery = v.Encode()
			http.Redirect(w, r, redirect.String(), 302)
		case "/token":
			r.ParseForm()
			mu.Lock()
			g, ok := codes[r.Form.Get("code")]
			delete(codes, r.Form.Get("code"))
			mu.Unlock()
			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(challenge[:]) != g.Challenge {
				http.Error(w, "invalid proof", 400)
				return
			}
			claims := map[string]any{"iss": provider.URL, "sub": "subject-one", "aud": "test-client", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": g.Nonce, "name": "统一用户"}
			switch g.Mode {
			case "nonce":
				claims["nonce"] = "wrong"
			case "audience":
				claims["aud"] = "other-client"
			case "issuer":
				claims["iss"] = "https://other.invalid"
			case "expired":
				claims["exp"] = time.Now().Add(-time.Hour).Unix()
			case "unbound":
				claims["sub"] = "unbound-subject"
			case "bind":
				claims["sub"] = "bound-subject"
			}
			h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "mock"})
			b, _ := json.Marshal(claims)
			signed := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(b)
			sum := sha256.Sum256([]byte(signed))
			signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
			if err != nil {
				http.Error(w, "sign", 500)
				return
			}
			if g.Mode == "signature" {
				signature[0] ^= 1
			}
			jsonReply(w, map[string]any{"access_token": "test-access", "token_type": "Bearer", "expires_in": 3600, "id_token": signed + "." + base64.RawURLEncoding.EncodeToString(signature)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	_, e = p.Exec(ctx, `UPDATE oidc_settings SET enabled=true,auto_login=true,auto_create=true,issuer=$1,client_id='test-client',client_secret='test-client-secret',redirect_uri=$2,revision=revision+1`, provider.URL, app.URL+"/api/v1/auth/oidc/callback")
	must(e)
	defer p.Exec(ctx, `UPDATE oidc_settings SET enabled=false,auto_login=false,auto_create=false,issuer='',client_id='',client_secret='',redirect_uri='',revision=revision+1`)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(target string) *http.Response {
		t.Helper()
		r, e := client.Get(target)
		must(e)
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r
	}
	begin := func(m, ret string) string {
		t.Helper()
		mu.Lock()
		mode = m
		mu.Unlock()
		r := get(app.URL + "/api/v1/auth/oidc/start?return=" + url.QueryEscape(ret))
		if r.StatusCode != 302 {
			t.Fatalf("start %d", r.StatusCode)
		}
		r = get(r.Header.Get("Location"))
		if r.StatusCode != 302 {
			t.Fatal("provider authorization failed")
		}
		return r.Header.Get("Location")
	}
	finish := func(callback string, success bool) {
		t.Helper()
		r := get(callback)
		loc := r.Header.Get("Location")
		if r.StatusCode != 303 || (strings.Contains(loc, "login-error") == success) {
			t.Fatalf("callback success=%v status=%d location=%s", success, r.StatusCode, loc)
		}
	}
	callback := begin("normal", "/#personal")
	// A browser without the transaction cookie cannot consume or complete another browser's login.
	foreign := &http.Client{CheckRedirect: client.CheckRedirect}
	r, e := foreign.Get(callback)
	must(e)
	r.Body.Close()
	if !strings.Contains(r.Header.Get("Location"), "login-error") {
		t.Fatal("browser binding missing")
	}
	finish(callback, true)
	finish(callback, false)
	var uid, role string
	var grantsCount int
	must(p.QueryRow(ctx, `SELECT u.id::text,u.role FROM users u JOIN user_identities i ON i.user_id=u.id WHERE i.issuer=$1 AND i.subject='subject-one'`, provider.URL).Scan(&uid, &role))
	must(p.QueryRow(ctx, `SELECT count(*) FROM user_library_access WHERE user_id=$1::uuid`, uid).Scan(&grantsCount))
	if role != "reader" || grantsCount != 0 {
		t.Fatal("OIDC user permissions")
	}
	for _, m := range []string{"nonce", "audience", "issuer", "expired", "signature"} {
		finish(begin(m, "https://evil.invalid/"), false)
	}
	_, e = p.Exec(ctx, `UPDATE oidc_settings SET auto_create=false`)
	must(e)
	finish(begin("unbound", "/"), false)
	// Bind an existing local user without replacing their UUID or personal records.
	hash, e := bcrypt.GenerateFromPassword([]byte("bind-password"), bcrypt.MinCost)
	must(e)
	var local string
	must(p.QueryRow(ctx, `INSERT INTO users(username,password_hash) VALUES('oidc-local',$1) RETURNING id::text`, string(hash)).Scan(&local))
	localToken := rand.Text()
	_, e = p.Exec(ctx, `INSERT INTO user_sessions(user_id,digest,expires_at) VALUES($1::uuid,$2,now()+interval '1 hour')`, local, digest(localToken))
	must(e)
	appURL, _ := url.Parse(app.URL)
	jar.SetCookies(appURL, []*http.Cookie{{Name: "cs_session", Value: localToken, Path: "/"}})
	req, e := http.NewRequest("POST", app.URL+"/api/v1/account/oidc/start", strings.NewReader(`{"password":"bind-password"}`))
	must(e)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-ComicShelf", "1")
	mu.Lock()
	mode = "bind"
	mu.Unlock()
	r, e = client.Do(req)
	must(e)
	var started struct {
		URL string `json:"url"`
	}
	must(json.NewDecoder(r.Body).Decode(&started))
	r.Body.Close()
	if started.URL == "" {
		t.Fatalf("bind start %d", r.StatusCode)
	}
	r = get(started.URL)
	finish(r.Header.Get("Location"), true)
	var linked string
	must(p.QueryRow(ctx, `SELECT user_id::text FROM user_identities WHERE issuer=$1 AND subject='bound-subject'`, provider.URL).Scan(&linked))
	if linked != local {
		t.Fatal("bound identity changed account")
	}
	// Disabling the user blocks a correctly signed SSO login.
	_, e = p.Exec(ctx, `UPDATE users SET enabled=false WHERE id=$1::uuid`, uid)
	must(e)
	finish(begin("normal", "/"), false)
	// Configuration changes invalidate an in-flight authorization transaction.
	callback = begin("bind", "/")
	_, e = p.Exec(ctx, `UPDATE oidc_settings SET revision=revision+1`)
	must(e)
	finish(callback, false)
	for _, v := range []string{"https://evil.invalid", "//evil.invalid", "/\\evil", "/api/v1/users"} {
		if returnPath(v) != "/" {
			t.Fatal("open redirect")
		}
	}
	t.Log(fmt.Sprintf("PASS OIDC: signed token, PKCE, browser/state/nonce, issuer/audience/expiry/signature, replay, provisioning defaults, existing account bind, disabled account and config invalidation (%s)", role))
}
