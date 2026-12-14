package main

import (
	"comicshelf/internal/db"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"math"
	"strconv"
	"strings"
	"time"
)

func (a api) opdsBook(c *gin.Context) {
	id := c.Param("id")
	if !validUUID(id) {
		fail(c, 404, "卷册不存在")
		return
	}
	uid := c.MustGet("admin").(db.AdminRow).ID
	ctx := c.Request.Context()
	var p progress
	var total int
	var title string
	var stamp *time.Time
	var valid bool
	err := a.pool.QueryRow(ctx, `SELECT src.id::text,src.page_count,src.media_version,coalesce(p.revision,0),coalesce(p.mode,pref.mode,'single'),coalesce(p.direction,pref.direction,'rtl'),coalesce(p.fit,pref.fit,'width'),coalesce(p.page,1),coalesce(p.completed,false),p.updated_at,current_progress.state IS NOT NULL AND current_progress.state<>'unread',concat_ws(' ',coalesce(nullif(t.chinese_title,''),t.title),b.kind||b.number)`+komgaFrom+` LEFT JOIN reader_preferences pref ON pref.user_id=$1 WHERE t.merged_into IS NULL AND `+scopeSQL(c, "t.root_id")+` AND b.id=$2::uuid`, uid, id).Scan(&p.Source, &total, &p.MediaVersion, &p.Revision, &p.Mode, &p.Direction, &p.Fit, &p.Page, &p.Completed, &stamp, &valid, &title)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, 404, "卷册不存在或未授权")
		return
	}
	if failed(c, err) {
		return
	}
	prefix := "/opds/books/" + id
	switch c.FullPath() {
	case "/opds/books/:id/manifest":
		order := make([]gin.H, 0, total)
		for i := 0; i < total; i++ {
			order = append(order, gin.H{"type": "image/jpeg", "href": prefix + "/pages/" + strconv.Itoa(i) + "?cs_static=page"})
		}
		c.Header("Content-Type", divinaType)
		c.JSON(200, gin.H{"@context": "https://readium.org/webpub-manifest/context.jsonld", "metadata": gin.H{"title": title, "identifier": "urn:uuid:" + id, "conformsTo": "https://readium.org/webpub-manifest/profiles/divina", "numberOfPages": total}, "links": []gin.H{{"rel": "self", "href": prefix + "/manifest", "type": divinaType}, {"rel": opdsProgressRel, "href": prefix + "/progression", "type": opdsProgressType}}, "readingOrder": order})
	case "/opds/books/:id/progression":
		status := 200
		if c.Request.Method == "PUT" {
			if c.ContentType() != opdsProgressType && c.ContentType() != "application/json" {
				fail(c, 415, "进度需要 JSON 格式")
				return
			}
			var in struct {
				Modified    time.Time
				Progression *float64
				References  []string
				Device      struct{ ID, Name string }
			}
			if c.ShouldBindJSON(&in) != nil || in.Modified.IsZero() || in.Modified.After(time.Now().Add(10*time.Minute)) || in.Device.ID == "" || in.Device.Name == "" || in.Progression == nil || *in.Progression < 0 || *in.Progression > 1 {
				fail(c, 400, "进度或设备信息无效")
				return
			}
			if stamp != nil && in.Modified.Before(*stamp) {
				c.Header("Content-Type", "application/problem+json")
				c.AbortWithStatusJSON(409, gin.H{"type": "https://registry.opds.io/error#progression-date", "title": "服务器已有更新的阅读进度"})
				return
			}
			// A fraction describes the start of a page. Clamp 100% to the final page.
			p.Page = min(total, 1+int(math.Floor(*in.Progression*float64(total)+1e-9)))
			p.Completed = *in.Progression == 1
			for _, ref := range in.References {
				if strings.HasPrefix(ref, "#page=") {
					n, err := strconv.Atoi(strings.TrimPrefix(ref, "#page="))
					if err != nil || n < 1 || n > total || p.Completed && n != total {
						fail(c, 400, "页码无效")
						return
					}
					p.Page = n
					break
				}
			}
			if p.Revision == 0 {
				status = 201
			}
			a.persistProgress(c, id, p, 0)
			if c.IsAborted() {
				return
			}
			if failed(c, a.pool.QueryRow(ctx, `SELECT page,completed,updated_at FROM reading_progress WHERE user_id=$1 AND book_id=$2::uuid`, uid, id).Scan(&p.Page, &p.Completed, &stamp)) {
				return
			}
		} else if !valid || stamp == nil {
			c.Status(200)
			return
		}
		ratio := float64(p.Page-1) / float64(total)
		if p.Completed {
			ratio = 1
		}
		c.Header("Content-Type", opdsProgressType)
		c.JSON(status, gin.H{"modified": stamp.UTC(), "device": gin.H{"id": "urn:comicshelf:reader", "name": "ComicShelf"}, "progression": ratio, "references": []string{fmt.Sprintf("#page=%d", p.Page)}})
	default:
		page := c.Param("page")
		kind := "cover"
		if page != "" {
			n, e := strconv.ParseUint(page, 10, 31)
			if e != nil || n >= uint64(total) {
				fail(c, 404, "页面不存在")
				return
			}
			page = strconv.Itoa(int(n) + 1)
			kind = "page"
		}
		c.Header("CDN-Cache-Control", "no-store")
		c.Header("X-ComicShelf-Resource", kind)
		c.Params = gin.Params{{Key: "id", Value: p.Source}, {Key: "page", Value: page}}
		a.coverHandler()(c)
	}
}
