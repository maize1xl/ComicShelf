package main

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/url"
	"strings"
)

type ptSiteInput struct {
	Name       string `json:"name"`
	Origin     string `json:"origin"`
	Enabled    bool   `json:"enabled"`
	SearchKind string `json:"search_kind"`
	SearchURL  string `json:"search_url"`
	Revision   int64  `json:"revision"`
	RootID     string `json:"root_id"`
	RemotePath string `json:"remote_path"`
}

func validatePTSite(in *ptSiteInput) bool {
	in.Name = strings.TrimSpace(in.Name)
	in.RemotePath = strings.TrimSpace(in.RemotePath)
	if in.RootID != "" && !validUUID(in.RootID) || len(in.RemotePath) > 2048 || strings.Contains(in.RemotePath, "..") {
		return false
	}
	if len([]rune(in.Name)) < 1 || len([]rune(in.Name)) > 100 {
		return false
	}
	u, e := ptURL(in.Origin)
	if e != nil || u.RawQuery != "" || u.Path != "" && u.Path != "/" {
		return false
	}
	in.Origin = u.Scheme + "://" + u.Host
	if in.SearchKind == "" {
		in.SearchKind = "none"
	}
	if in.SearchKind != "none" && in.SearchKind != "torznab" {
		return false
	}
	if in.SearchURL != "" {
		search, e := ptURL(in.SearchURL)
		if e != nil || !samePTOrigin(u, search) {
			return false
		}
	}
	return true
}
func samePTOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (a api) ptSites(g *gin.RouterGroup) {
	g.GET("/pt/sites", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT s.id::text,s.name,s.origin,s.enabled,s.search_kind,(s.search_url<>'') AS has_search_url,s.cookie_sync_enabled,(s.cookie_cipher<>'') AS has_cookie,s.last_checked_at,s.last_error,s.revision,coalesce(s.root_id::text,'') AS root_id,s.remote_path,(SELECT count(*) FROM pt_feeds f WHERE f.site_id=s.id) AS feeds FROM pt_sites s ORDER BY s.created_at,s.id`)
		if failed(c, e) {
			return
		}
		result, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, result)
		}
	})
	save := func(c *gin.Context) {
		var in ptSiteInput
		id := c.Param("id")
		if c.ShouldBindJSON(&in) != nil || !validatePTSite(&in) || id != "" && (!validUUID(id) || in.Revision < 1) {
			fail(c, 400, "请填写站点名称、有效根地址及同站搜索接口")
			return
		}
		if in.RootID != "" && !a.allowObject(c, "root", in.RootID) {
			return
		}
		a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			if id == "" {
				if in.SearchKind == "torznab" && in.SearchURL == "" {
					fail(c, 400, "实时搜索需要配置接口地址")
					return
				}
				var count int
				if failed(c, conn.QueryRow(ctx, `SELECT count(*) FROM pt_sites`).Scan(&count)) {
					return
				}
				if count >= 100 {
					fail(c, 409, "最多配置100个站点")
					return
				}
				if failed(c, conn.QueryRow(ctx, `INSERT INTO pt_sites(name,origin,enabled,search_kind,search_url,root_id,remote_path) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7) RETURNING id::text`, in.Name, in.Origin, in.Enabled, in.SearchKind, in.SearchURL, in.RootID, in.RemotePath).Scan(&id)) {
					return
				}
			} else {
				var previous, previousOrigin string
				e := conn.QueryRow(ctx, `SELECT search_url,origin FROM pt_sites WHERE id=$1::uuid`, id).Scan(&previous, &previousOrigin)
				if e == pgx.ErrNoRows {
					fail(c, 404, "站点不存在")
					return
				}
				if failed(c, e) {
					return
				}
				if in.Origin != previousOrigin {
					var hasResults bool
					if failed(c, conn.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pt_items WHERE site_id=$1::uuid)`, id).Scan(&hasResults)) {
						return
					}
					if hasResults {
						fail(c, 409, "站点已有搜索记录，请停用后另建新站点以保留历史归属")
						return
					}
				}
				if in.SearchKind == "none" {
					in.SearchURL = ""
				} else if in.SearchURL == "" {
					in.SearchURL = previous
				}
				if in.SearchKind == "torznab" && (in.SearchURL == "" || !validatePTSite(&in)) {
					fail(c, 400, "修改站点地址后须提供同站搜索接口")
					return
				}
				rows, e := conn.Query(ctx, `SELECT url FROM pt_feeds WHERE site_id=$1::uuid`, id)
				if failed(c, e) {
					return
				}
				urls, e := pgx.CollectRows(rows, pgx.RowTo[string])
				if failed(c, e) {
					return
				}
				origin, _ := url.Parse(in.Origin)
				for _, raw := range urls {
					feed, e := url.Parse(raw)
					if e != nil || !samePTOrigin(origin, feed) {
						fail(c, 409, "站点仍有关联订阅，请先解绑再修改根地址")
						return
					}
				}
				tag, e := conn.Exec(ctx, `UPDATE pt_sites SET name=$2,cookie_sync_enabled=CASE WHEN origin=$3 THEN cookie_sync_enabled ELSE false END,cookie_cipher=CASE WHEN origin=$3 THEN cookie_cipher ELSE '' END,origin=$3,enabled=$4,search_kind=$5,search_url=$6,revision=revision+1,root_id=NULLIF($8,'')::uuid,remote_path=$9 WHERE id=$1::uuid AND revision=$7`, id, in.Name, in.Origin, in.Enabled, in.SearchKind, in.SearchURL, in.Revision, in.RootID, in.RemotePath)
				if failed(c, e) {
					return
				}
				if tag.RowsAffected() != 1 {
					fail(c, 409, "站点配置已变更，请重新加载")
					return
				}
			}
			ptAudit(ctx, conn, c, "pt.site", id)
			c.JSON(200, gin.H{"id": id})
		})
	}
	g.POST("/pt/sites/:id/test", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "站点编号无效")
			return
		}
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			var kind, raw, origin string
			e := conn.QueryRow(ctx, `SELECT search_kind,search_url,origin FROM pt_sites WHERE id=$1::uuid AND enabled`, c.Param("id")).Scan(&kind, &raw, &origin)
			if e == pgx.ErrNoRows {
				fail(c, 409, "请先启用站点")
				return
			}
			if failed(c, e) {
				return
			}
			if kind == "torznab" {
				_, e = ptFetchWithClient(ctx, siteClient(ctx, conn, c.Param("id")), raw, kind, "")
			} else {
				_, e = ptHTTP(ctx, siteClient(ctx, conn, c.Param("id")), "GET", origin, nil)
			}
			note := ""
			if e != nil {
				note = "站点连接失败，请检查地址、凭据及登录状态"
			}
			if _, err := conn.Exec(ctx, `UPDATE pt_sites SET last_checked_at=now(),last_error=$2 WHERE id=$1::uuid`, c.Param("id"), note); failed(c, err) {
				return
			}
			ptAudit(ctx, conn, c, "pt.site.test", c.Param("id"))
			if e != nil {
				fail(c, 502, note)
				return
			}
			c.JSON(200, gin.H{"ok": true})
		})
	})
	g.POST("/pt/sites", save)
	g.PUT("/pt/sites/:id", save)
	g.PUT("/pt/feeds/:id/site", func(c *gin.Context) {
		var in struct {
			SiteID   string `json:"site_id"`
			Revision int64  `json:"revision"`
		}
		if !validUUID(c.Param("id")) || c.ShouldBindJSON(&in) != nil || in.Revision < 1 || in.SiteID != "" && !validUUID(in.SiteID) {
			fail(c, 400, "站点绑定无效")
			return
		}
		a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			if in.SiteID != "" {
				var origin, raw string
				e := conn.QueryRow(ctx, `SELECT s.origin,f.url FROM pt_sites s CROSS JOIN pt_feeds f WHERE s.id=$1::uuid AND f.id=$2::uuid`, in.SiteID, c.Param("id")).Scan(&origin, &raw)
				if e == pgx.ErrNoRows {
					fail(c, 404, "站点或订阅不存在")
					return
				}
				if failed(c, e) {
					return
				}
				site, _ := url.Parse(origin)
				feed, e := url.Parse(raw)
				if e != nil || !samePTOrigin(site, feed) {
					fail(c, 400, "订阅地址必须属于绑定站点")
					return
				}
			}
			tag, e := conn.Exec(ctx, `UPDATE pt_feeds SET site_id=NULLIF($2,'')::uuid,revision=revision+1 WHERE id=$1::uuid AND revision=$3`, c.Param("id"), in.SiteID, in.Revision)
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "订阅已变更，请重新加载")
				return
			}
			ptAudit(ctx, conn, c, "pt.feed.site", c.Param("id"))
			c.Status(204)
		})
	})
}
