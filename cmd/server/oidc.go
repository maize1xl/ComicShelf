package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"comicshelf/internal/db"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
)

type oidcSettings struct {
	Enabled    bool   `json:"enabled"`
	AutoLogin  bool   `json:"auto_login"`
	AutoCreate bool   `json:"auto_create"`
	Issuer     string `json:"issuer"`
	ClientID   string `json:"client_id"`
	Secret     string `json:"-"`
	Redirect   string `json:"redirect_uri"`
	Revision   int64  `json:"revision"`
	HasSecret  bool   `json:"has_secret"`
}

func (a api) oidcConfig(ctx context.Context) (s oidcSettings, e error) {
	e = a.pool.QueryRow(ctx, `SELECT enabled,auto_login,auto_create,issuer,client_id,client_secret,redirect_uri,revision FROM oidc_settings`).Scan(&s.Enabled, &s.AutoLogin, &s.AutoCreate, &s.Issuer, &s.ClientID, &s.Secret, &s.Redirect, &s.Revision)
	s.HasSecret = s.Secret != ""
	return
}
func secureOIDCURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}
func returnPath(s string) string {
	if len(s) <= 1000 && !strings.ContainsAny(s, "\r\n\\") && (s == "/" || strings.HasPrefix(s, "/#")) {
		return s
	}
	return "/"
}
func oidcHTTP(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect not allowed") }})
}
func discover(ctx context.Context, s oidcSettings) (*oidc.Provider, *oauth2.Config, error) {
	if !secureOIDCURL(s.Issuer) || !secureOIDCURL(s.Redirect) || s.ClientID == "" {
		return nil, nil, errors.New("invalid configuration")
	}
	p, e := oidc.NewProvider(ctx, s.Issuer)
	if e != nil {
		return nil, nil, e
	}
	var doc struct {
		Authorization string `json:"authorization_endpoint"`
		Token         string `json:"token_endpoint"`
		JWKS          string `json:"jwks_uri"`
	}
	if e = p.Claims(&doc); e != nil {
		return nil, nil, e
	}
	if !secureOIDCURL(doc.Authorization) || !secureOIDCURL(doc.Token) || !secureOIDCURL(doc.JWKS) {
		return nil, nil, errors.New("insecure provider endpoints")
	}
	return p, &oauth2.Config{ClientID: s.ClientID, ClientSecret: s.Secret, RedirectURL: s.Redirect, Scopes: []string{oidc.ScopeOpenID, "profile"}, Endpoint: p.Endpoint()}, nil
}
func (a api) oidcPublic(g *gin.RouterGroup) {
	g.GET("/auth/options", func(c *gin.Context) {
		s, e := a.oidcConfig(c.Request.Context())
		if !failed(c, e) {
			c.JSON(200, gin.H{"enabled": s.Enabled, "auto_login": s.Enabled && s.AutoLogin})
		}
	})
	g.GET("/auth/oidc/start", func(c *gin.Context) { a.startOIDC(c, false) })
	g.GET("/auth/oidc/callback", a.oidcCallback)
}
func (a api) oidcAdmin(g *gin.RouterGroup) {
	g.GET("/sso", func(c *gin.Context) {
		s, e := a.oidcConfig(c.Request.Context())
		if !failed(c, e) {
			c.JSON(200, s)
		}
	})
	g.PUT("/sso", a.saveOIDC)
	g.POST("/account/oidc/start", func(c *gin.Context) { a.startOIDC(c, true) })
}
func (a api) saveOIDC(c *gin.Context) {
	var v struct {
		oidcSettings
		SecretInput *string `json:"client_secret"`
	}
	if c.ShouldBindJSON(&v) != nil || v.Revision < 1 || !personalText(v.Issuer, 1000) || !personalText(v.ClientID, 300) || !personalText(v.Redirect, 1000) || v.SecretInput != nil && !personalText(*v.SecretInput, 4000) {
		fail(c, 400, "无效的 OIDC 配置")
		return
	}
	s, e := a.oidcConfig(c.Request.Context())
	if failed(c, e) {
		return
	}
	if v.SecretInput != nil {
		s.Secret = *v.SecretInput
	}
	v.Secret = s.Secret
	v.Issuer = strings.TrimSpace(v.Issuer)
	v.ClientID = strings.TrimSpace(v.ClientID)
	v.Redirect = strings.TrimSpace(v.Redirect)
	if v.Enabled {
		redirect, e := url.Parse(v.Redirect)
		if e != nil || redirect.Path != "/api/v1/auth/oidc/callback" || redirect.RawQuery != "" {
			fail(c, 400, "回调地址必须为站点地址加 /api/v1/auth/oidc/callback")
			return
		}
		if _, _, e = discover(oidcHTTP(c.Request.Context()), v.oidcSettings); e != nil {
			fail(c, 422, "无法验证身份提供商，请检查 HTTPS 地址、发现文档和网络")
			return
		}
	}
	ctx := c.Request.Context()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, `UPDATE oidc_settings SET enabled=$1,auto_login=$2,auto_create=$3,issuer=$4,client_id=$5,client_secret=$6,redirect_uri=$7,revision=revision+1 WHERE revision=$8`, v.Enabled, v.AutoLogin, v.AutoCreate, v.Issuer, v.ClientID, v.Secret, v.Redirect, v.Revision)
	if failed(c, e) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "SSO 配置已更新，请刷新")
		return
	}
	_, e = tx.Exec(ctx, `DELETE FROM oidc_transactions`)
	if failed(c, e) || failed(c, audit(ctx, tx, c.MustGet("admin").(db.AdminRow).ID, "oidc.configure", v.Issuer)) || failed(c, tx.Commit(ctx)) {
		return
	}
	v.Revision++
	v.HasSecret = v.Secret != ""
	c.JSON(200, v.oidcSettings)
}
func (a api) startOIDC(c *gin.Context, bind bool) {
	if !a.limit.Allow() {
		fail(c, 429, "登录请求过于频繁，请稍后再试")
		return
	}
	ctx := oidcHTTP(c.Request.Context())
	s, e := a.oidcConfig(ctx)
	if failed(c, e) {
		return
	}
	if !s.Enabled {
		fail(c, 409, "单点登录未启用")
		return
	}
	var user pgtype.UUID
	var binding []byte
	ret := returnPath(c.Query("return"))
	if bind {
		var v struct {
			Password string `json:"password"`
		}
		if c.ShouldBindJSON(&v) != nil {
			fail(c, 400, "请填写本地密码")
			return
		}
		user = c.MustGet("admin").(db.AdminRow).ID
		var hash string
		e = a.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1 AND enabled`, user).Scan(&hash)
		if failed(c, e) {
			return
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(v.Password)) != nil {
			fail(c, 403, "绑定身份需验证当前本地密码")
			return
		}
		binding = session(c)
		ret = "/#account"
	}
	_, config, e := discover(ctx, s)
	if e != nil {
		fail(c, 503, "身份服务暂不可用，可使用本地登录")
		return
	}
	state, browser, nonce := rand.Text(), rand.Text(), rand.Text()
	verifier := oauth2.GenerateVerifier()
	tx, e := a.pool.Begin(ctx)
	if failed(c, e) {
		return
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `DELETE FROM oidc_transactions WHERE expires_at<=now()`)
	if failed(c, e) {
		return
	}
	_, e = tx.Exec(ctx, `INSERT INTO oidc_transactions(state_hash,browser_hash,nonce,verifier,return_path,bind_user,bind_session,config_revision) SELECT $1,$2,$3,$4,$5,$6,$7,$8 FROM oidc_settings WHERE revision=$8 AND enabled`, digest(state), digest(browser), nonce, verifier, ret, user, binding, s.Revision)
	if failed(c, e) || failed(c, tx.Commit(ctx)) {
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("cs_oidc", browser, 300, "/api/v1/auth/oidc", "", strings.HasPrefix(s.Redirect, "https://"), true)
	target := config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("prompt", "select_account"))
	if bind {
		c.JSON(200, gin.H{"url": target})
	} else {
		c.Redirect(302, target)
	}
}
func oidcFailure(c *gin.Context) { c.Redirect(303, "/?local=1#login-error") }
func (a api) oidcCallback(c *gin.Context) {
	ctx := oidcHTTP(c.Request.Context())
	browser, _ := c.Cookie("cs_oidc")
	state := c.Query("state")
	if browser == "" || state == "" || len(state) > 300 {
		oidcFailure(c)
		return
	}
	var nonce, verifier, ret string
	var user pgtype.UUID
	var binding []byte
	var rev int64
	e := a.pool.QueryRow(ctx, `DELETE FROM oidc_transactions WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now() RETURNING nonce,verifier,return_path,bind_user,bind_session,config_revision`, digest(state), digest(browser)).Scan(&nonce, &verifier, &ret, &user, &binding, &rev)
	if e != nil {
		oidcFailure(c)
		return
	}
	s, e := a.oidcConfig(ctx)
	if e != nil || !s.Enabled || s.Revision != rev || c.Query("error") != "" || c.Query("code") == "" {
		oidcFailure(c)
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("cs_oidc", "", -1, "/api/v1/auth/oidc", "", strings.HasPrefix(s.Redirect, "https://"), true)
	provider, config, e := discover(ctx, s)
	if e != nil {
		oidcFailure(c)
		return
	}
	token, e := config.Exchange(ctx, c.Query("code"), oauth2.VerifierOption(verifier))
	if e != nil {
		oidcFailure(c)
		return
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		oidcFailure(c)
		return
	}
	id, e := provider.Verifier(&oidc.Config{ClientID: s.ClientID, SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256}}).Verify(ctx, raw)
	if e != nil || id.Subject == "" || len(id.Subject) > 1000 || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		oidcFailure(c)
		return
	}
	if id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		oidcFailure(c)
		return
	}
	tx, e := a.pool.Begin(ctx)
	if e != nil {
		oidcFailure(c)
		return
	}
	defer tx.Rollback(ctx)
	var current int64
	e = tx.QueryRow(ctx, `SELECT revision FROM oidc_settings WHERE enabled FOR SHARE`).Scan(&current)
	if e != nil || current != rev {
		oidcFailure(c)
		return
	}
	_, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(318704061)`)
	if e != nil {
		oidcFailure(c)
		return
	}
	if user.Valid {
		var exists bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM users u JOIN user_sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.enabled AND s.digest=$2 AND s.expires_at>now())`, user, binding).Scan(&exists)
		if e != nil || !exists || subtle.ConstantTimeCompare(session(c), binding) != 1 {
			oidcFailure(c)
			return
		}
		_, e = tx.Exec(ctx, `INSERT INTO user_identities(user_id,issuer,subject) VALUES($1,$2,$3)`, user, s.Issuer, id.Subject)
		if e != nil {
			oidcFailure(c)
			return
		}
		if audit(ctx, tx, user, "identity.bind", s.Issuer) != nil || tx.Commit(ctx) != nil {
			oidcFailure(c)
			return
		}
		c.Redirect(303, returnPath(ret))
		return
	}
	e = tx.QueryRow(ctx, `SELECT user_id FROM user_identities WHERE issuer=$1 AND subject=$2`, s.Issuer, id.Subject).Scan(&user)
	if errors.Is(e, pgx.ErrNoRows) && s.AutoCreate {
		var claims struct {
			Name string `json:"name"`
		}
		_ = id.Claims(&claims)
		name := []rune(strings.ReplaceAll(claims.Name, "\x00", ""))
		if len(name) > 80 {
			name = name[:80]
		}
		e = tx.QueryRow(ctx, `INSERT INTO users(username,password_hash,role,display_name) VALUES($1,'!','reader',$2) RETURNING id`, "oidc_"+strings.ToLower(rand.Text()), string(name)).Scan(&user)
		if e == nil {
			_, e = tx.Exec(ctx, `INSERT INTO user_identities(user_id,issuer,subject) VALUES($1,$2,$3)`, user, s.Issuer, id.Subject)
		}
		if e == nil {
			e = audit(ctx, tx, user, "user.oidc_create", uidText(user))
		}
	}
	if e != nil {
		oidcFailure(c)
		return
	}
	var enabled bool
	e = tx.QueryRow(ctx, `SELECT enabled FROM users WHERE id=$1 FOR SHARE`, user).Scan(&enabled)
	if e != nil || !enabled {
		oidcFailure(c)
		return
	}
	sessionToken := rand.Text()
	_, e = tx.Exec(ctx, `DELETE FROM user_sessions WHERE digest=$1`, session(c))
	if e == nil {
		_, e = tx.Exec(ctx, `INSERT INTO user_sessions(digest,user_id,expires_at,user_agent,auth_method) VALUES($1,$2,now()+interval '12 hours',$3,'oidc')`, digest(sessionToken), user, shortAgent(c.Request.UserAgent()))
	}
	if e != nil || audit(ctx, tx, user, "login.oidc", s.Issuer) != nil || tx.Commit(ctx) != nil {
		oidcFailure(c)
		return
	}
	cookie(c, sessionToken, 43200)
	c.Redirect(303, returnPath(ret))
}
