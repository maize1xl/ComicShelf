package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type cloudOptions struct {
	Enabled  bool     `json:"enabled"`
	Endpoint string   `json:"endpoint"`
	Minutes  int      `json:"interval_minutes"`
	Sites    []string `json:"sites"`
	Revision int64    `json:"revision"`
	User     string   `json:"user"`
	Password string   `json:"password"`
	Clear    bool     `json:"clear"`
}

func (a api) cookieConfig(g *gin.RouterGroup) {
	g.GET("/pt/cookie-config", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT enabled,endpoint,interval_minutes,revision,last_error,last_run,credentials<>'' AS configured,ARRAY(SELECT id::text FROM pt_sites WHERE cookie_sync_enabled) AS sites FROM pt_cookie_config`)
		if failed(c, e) {
			return
		}
		v, e := pgx.CollectOneRow(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, v)
		}
	})
	g.PUT("/pt/cookie-config", func(c *gin.Context) {
		var in cloudOptions
		if c.ShouldBindJSON(&in) != nil || in.Minutes < 15 || in.Minutes > 10080 || len(in.Sites) > 100 || len(in.User) > 200 || len(in.Password) > 2048 {
			fail(c, 400, "请核对同步周期和站点")
			return
		}
		in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
		if in.Endpoint != "" && (!aiURL(in.Endpoint) || !strings.HasPrefix(in.Endpoint, "https://")) {
			fail(c, 400, "请填写 HTTPS 服务地址，不带参数")
			return
		}
		for _, id := range in.Sites {
			if !validUUID(id) {
				fail(c, 400, "无效站点")
				return
			}
		}
		a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			tx, e := conn.Begin(ctx)
			if failed(c, e) {
				return
			}
			defer tx.Rollback(ctx)
			var old, secret string
			if failed(c, tx.QueryRow(ctx, `SELECT endpoint,credentials FROM pt_cookie_config FOR UPDATE`).Scan(&old, &secret)) {
				return
			}
			changed := in.Clear || in.User != "" || in.Password != "" || in.Endpoint != old
			if in.Clear {
				secret = ""
				in.Enabled = false
			} else if in.User != "" || in.Password != "" {
				if in.Endpoint == "" || in.User == "" || in.Password == "" || strings.ContainsAny(in.User, "/\\?# \r\n") || in.User == "." || in.User == ".." {
					fail(c, 400, "请同时填写有效的用户 Key 和加密密码")
					return
				}
				data, _ := json.Marshal([]string{in.User, in.Password})
				secret, e = sealAIKey("cloud:"+in.Endpoint, string(data))
				if failed(c, e) {
					return
				}
			} else if old != in.Endpoint && secret != "" {
				fail(c, 400, "更换服务地址时请重新输入凭据或清除原配置")
				return
			}
			if in.Enabled && (secret == "" || len(in.Sites) == 0) {
				fail(c, 400, "启用前请配置凭据并选择允许同步的站点")
				return
			}
			var count int
			if failed(c, tx.QueryRow(ctx, `SELECT count(*) FROM pt_sites WHERE id::text=ANY($1::text[]) AND origin LIKE 'https://%'`, in.Sites).Scan(&count)) {
				return
			}
			if count != len(in.Sites) {
				fail(c, 400, "只允许已配置的 HTTPS 站点")
				return
			}
			tag, e := tx.Exec(ctx, `UPDATE pt_cookie_config SET enabled=$1,endpoint=$2,credentials=$3,interval_minutes=$4,revision=revision+1,next_run=now(),last_error='',last_run=CASE WHEN $6 THEN NULL ELSE last_run END WHERE revision=$5`, in.Enabled, in.Endpoint, secret, in.Minutes, in.Revision, changed)
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "配置已更新，请刷新")
				return
			}
			if in.Sites == nil {
				in.Sites = []string{}
			}
			_, e = tx.Exec(ctx, `UPDATE pt_sites SET cookie_sync_enabled=id::text=ANY($1::text[]),cookie_cipher=CASE WHEN $2 OR NOT(id::text=ANY($1::text[])) THEN '' ELSE cookie_cipher END`, in.Sites, changed)
			if failed(c, e) || failed(c, tx.Commit(ctx)) {
				return
			}
			ptAudit(ctx, conn, c, "pt.cloud.configure", "settings")
			c.Status(204)
		})
	})
	for _, mode := range []string{"test", "sync"} {
		g.POST("/pt/cookie-config/"+mode, func(c *gin.Context) {
			a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
				n, e := cloudSync(ctx, conn, mode == "test")
				if e != nil {
					fail(c, 502, "同步未完成，请检查开关、站点、网络和凭据")
					return
				}
				ptAudit(ctx, conn, c, "pt.cloud."+mode, "settings")
				c.JSON(200, gin.H{"matched_sites": n})
			})
		})
	}
}
func cloudSync(ctx context.Context, conn *pgxpool.Conn, test bool) (count int, err error) {
	var endpoint, secret string
	if e := conn.QueryRow(ctx, `SELECT endpoint,credentials FROM pt_cookie_config WHERE enabled AND (SELECT enabled FROM pt_settings) AND EXISTS(SELECT FROM pt_sites WHERE cookie_sync_enabled AND enabled)`).Scan(&endpoint, &secret); e != nil {
		return 0, e
	}
	if !test {
		defer func() {
			msg := ""
			if err != nil {
				msg = "同步失败，保留上次有效配置"
			}
			_, _ = conn.Exec(ctx, `UPDATE pt_cookie_config SET last_run=now(),last_error=$1,next_run=now()+make_interval(mins=>interval_minutes)`, msg)
		}()
	}
	raw, e := (aiConfig{Endpoint: "cloud:" + endpoint, Secret: secret}).key()
	var pair []string
	if e != nil || json.Unmarshal([]byte(raw), &pair) != nil || len(pair) != 2 {
		return 0, errors.New("凭据不可用")
	}
	data, e := ptHTTP(ctx, ptClient(), "GET", endpoint+"/get/"+url.PathEscape(pair[0]), nil)
	if e != nil {
		return 0, e
	}
	return applyCloud(ctx, conn, data, pair[0], pair[1], test)
}
func applyCloud(ctx context.Context, conn *pgxpool.Conn, data []byte, user, password string, test bool) (count int, err error) {
	payload, e := cloudData(data, user, password)
	if e != nil {
		return 0, e
	}
	rows, e := conn.Query(ctx, `SELECT id::text,origin FROM pt_sites WHERE enabled AND cookie_sync_enabled AND origin LIKE 'https://%'`)
	if e != nil {
		return 0, e
	}
	type site struct{ id, origin string }
	sites, e := pgx.CollectRows(rows, func(r pgx.CollectableRow) (site, error) { var s site; e := r.Scan(&s.id, &s.origin); return s, e })
	if e != nil {
		return 0, e
	}
	tx, e := conn.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	for _, s := range sites {
		u, e := ptURL(s.origin)
		if e != nil {
			return 0, e
		}
		cookies := payload.forSite(u, time.Now())
		if len(cookies) == 0 {
			continue
		}
		count++
		if test {
			continue
		}
		buf, _ := json.Marshal(cookies)
		sealed, e := sealAIKey("site:"+s.id+":"+s.origin, string(buf))
		if e != nil {
			return 0, e
		}
		if _, e = tx.Exec(ctx, `UPDATE pt_sites SET cookie_cipher=$2 WHERE id=$1::uuid AND enabled AND cookie_sync_enabled`, s.id, sealed); e != nil {
			return 0, e
		}
	}
	if count == 0 && !test {
		return 0, errors.New("未匹配有效站点")
	}
	return count, tx.Commit(ctx)
}
func siteClient(ctx context.Context, conn *pgxpool.Conn, id string) *http.Client {
	client := ptClient()
	if id == "" {
		return client
	}
	var origin, sealed string
	if conn.QueryRow(ctx, `SELECT origin,cookie_cipher FROM pt_sites WHERE id=$1::uuid AND enabled AND cookie_sync_enabled AND cookie_cipher<>'' AND (SELECT enabled FROM pt_cookie_config) AND (SELECT enabled FROM pt_settings)`, id).Scan(&origin, &sealed) != nil {
		return client
	}
	raw, e := (aiConfig{Endpoint: "site:" + id + ":" + origin, Secret: sealed}).key()
	var cookies []*http.Cookie
	u, err := ptURL(origin)
	if e != nil || err != nil || u.Scheme != "https" || json.Unmarshal([]byte(raw), &cookies) != nil {
		return client
	}
	client.Jar.SetCookies(u, cookies)
	return client
}
