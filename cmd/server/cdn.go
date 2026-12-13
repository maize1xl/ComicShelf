package main

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type assetCDN struct {
	Pages    bool   `json:"page_enabled"`
	Enabled  bool   `json:"enabled"`
	Origin   string `json:"origin"`
	Revision int64  `json:"revision"`
}

var cdnHost = regexp.MustCompile(`^https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func (s assetCDN) valid() bool {
	return (!s.Enabled && s.Origin == "") || len(s.Origin) <= 261 && cdnHost.MatchString(s.Origin)
}
func (a api) cdnSettings(c *gin.Context) {
	if c.GetBool("token") || c.GetString("role") != "admin" {
		fail(c, 403, "仅管理员账号可以配置静态资源")
		return
	}
	var s assetCDN
	ctx := c.Request.Context()
	if c.Request.Method == "GET" {
		if !failed(c, a.pool.QueryRow(ctx, `SELECT enabled,origin,revision,page_enabled FROM asset_cdn`).Scan(&s.Enabled, &s.Origin, &s.Revision, &s.Pages)) {
			c.JSON(200, s)
		}
		return
	}
	if c.ShouldBindJSON(&s) != nil {
		fail(c, 400, "配置无效")
		return
	}
	s.Origin = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Origin)), "/")
	if !s.valid() {
		fail(c, 400, "使用 HTTPS 域名，不含路径、端口或参数")
		return
	}
	tag, err := a.pool.Exec(ctx, `UPDATE asset_cdn SET enabled=$1,origin=$2,revision=revision+1,page_enabled=$4,
 page_key=CASE WHEN page_enabled<>$4 THEN gen_random_uuid() ELSE page_key END WHERE revision=$3`, s.Enabled, s.Origin, s.Revision, s.Pages)
	if failed(c, err) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "设置已修改，请刷新")
		return
	}
	s.Revision++
	c.JSON(200, s)
}

var assetRef = regexp.MustCompile(`(?:src|href)="/assets/[a-zA-Z0-9_.-]+"`)

func (a api) indexHandler(dist fs.FS) gin.HandlerFunc {
	local, _ := fs.ReadFile(dist, "index.html")
	const marker = "{{CDN_ORIGIN}}"
	secured := assetRef.ReplaceAllStringFunc(string(local), func(attr string) string {
		_, path, _ := strings.Cut(attr, `="/`)
		path = strings.TrimSuffix(path, `"`)
		data, err := fs.ReadFile(dist, path)
		if err != nil || !versionedAsset.MatchString(strings.TrimPrefix(path, "assets/")) {
			return attr
		}
		sum := sha512.Sum384(data)
		return `integrity="sha384-` + base64.StdEncoding.EncodeToString(sum[:]) + `" ` + strings.Replace(attr, `"/assets/`, `"`+marker+`/assets/`, 1)
	})
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		var s assetCDN
		if a.pool != nil && c.Query("local") != "1" && c.Query("cdn") != "off" {
			ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
			defer cancel()
			if a.pool.QueryRow(ctx, `SELECT enabled,origin FROM asset_cdn`).Scan(&s.Enabled, &s.Origin) == nil && s.Enabled && s.valid() {
				c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self' "+s.Origin+"; img-src 'self' data: "+s.Origin+"; style-src 'self' 'unsafe-inline' "+s.Origin+"; frame-ancestors 'none'; base-uri 'none'")
				c.Header("Referrer-Policy", "no-referrer")
				c.Data(200, "text/html; charset=utf-8", []byte(strings.ReplaceAll(secured, marker, s.Origin)))
				return
			}
		}
		c.Data(200, "text/html; charset=utf-8", local)
	}
}
