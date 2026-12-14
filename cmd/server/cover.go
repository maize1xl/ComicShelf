package main

import (
	"comicshelf/internal/scanner"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"strconv"
	"strings"
	"time"
)

func (a api) coverHandler() gin.HandlerFunc {
	cache := a.images
	return func(c *gin.Context) {
		var id pgtype.UUID
		if id.Scan(c.Param("id")) != nil {
			fail(c, 400, "无效的来源编号")
			return
		}
		page := 1
		pageParam := c.Param("page")
		epubImage := c.Param("image") != ""
		if epubImage {
			pageParam = c.Param("part")
		}
		reading := pageParam != ""
		if reading {
			n, e := strconv.ParseUint(pageParam, 10, 31)
			if e != nil || n == 0 {
				fail(c, 400, "页码从 1 开始")
				return
			}
			page = int(n)
		}
		ctx := c.Request.Context()
		var dir, relative, format, entry, version, hint string
		err := a.pool.QueryRow(ctx, `SELECT r.root_path,s.relative_path,s.format,CASE WHEN s.format='PDF' THEN ($2::int+1)::text ELSE s.entries->>($2::int) END,s.id::text||'/'||s.media_version::text,s.encoding_hint FROM sources s JOIN library_roots r ON r.id=s.root_id WHERE s.id=$1 AND NOT s.missing AND s.format IN ('IMAGES','ZIP','RAR4','RAR5','7Z','PDF','EPUB') AND CASE WHEN s.format='PDF' THEN s.page_count ELSE jsonb_array_length(s.entries) END>$2::int`, id, page-1).Scan(&dir, &relative, &format, &entry, &version, &hint)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(c, 404, "图片不存在或暂不支持该格式")
			return
		}
		if failed(c, err) {
			return
		}
		if ticket, signed := c.GetQuery("cs_ticket"); signed {
			if !reading || epubImage || format == "EPUB" || !validPageTicket(ticket, a.pageKey(c), session(c), version, time.Now().Unix()) {
				fail(c, 403, "正文链接已失效，请重新加载")
				return
			}
			c.Header("X-ComicShelf-Page-Verified", "1")
		}
		if epubImage {
			n, e := strconv.Atoi(c.Param("image"))
			if e != nil || n < 1 || format != "EPUB" {
				fail(c, 400, "无效的章节图片")
				return
			}
			_, images, e := scanner.ReadPart(dir, relative, entry)
			if e != nil || n > len(images) {
				fail(c, 404, "章节图片不存在")
				return
			}
			entry = images[n-1]
			format = "ZIP"
			hint = ""
		}
		settings, err := a.q.Settings(ctx)
		if failed(c, err) {
			return
		}
		spec := scanner.Spec{Width: int(settings.CoverWidth), Height: int(settings.CoverWidth) * 3 / 2, Quality: int(settings.CoverQuality)}
		if reading {
			spec = scanner.Spec{Width: int(settings.PageWidth), Height: 8192, Quality: int(settings.PageQuality)}
		}
		if reading {
			readingUntil.Store(time.Now().Unix() + 20)
		}
		jpegPage := strings.HasPrefix(c.FullPath(), "/opds/") || strings.HasPrefix(c.FullPath(), "/komga/") && (c.Query("convert") == "jpeg" || c.Query("convert") == "jpg")
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("webp1/%s/%t/%d/%v/%s", version, reading, page, spec, entry))))
		etag := `"` + key + `"`
		if jpegPage {
			etag = `"jpeg1-` + key + `"`
		}
		c.Header("ETag", etag)
		c.Header("Cache-Control", "private, no-cache")
		c.Header("Vary", "Authorization, Cookie")
		if strings.HasPrefix(c.FullPath(), "/komga/") {
			c.Header("Vary", "Authorization, Cookie, X-Auth-Token")
		}
		for _, candidate := range strings.Split(c.GetHeader("If-None-Match"), ",") {
			candidate = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(candidate), "W/"))
			if candidate == etag || candidate == "*" {
				c.Status(304)
				return
			}
		}
		data, hit, err := cache.get(ctx, key, settings, func() ([]byte, error) {
			return scanner.RenderWithEncoding(ctx, dir, relative, format, entry, spec, hint)
		})
		if errors.Is(err, scanner.ErrCoverLimit) {
			fail(c, 413, "图片超过安全处理上限")
			return
		}
		if err != nil {
			fail(c, 422, "图片暂不可用")
			return
		}
		c.Header("X-Image-Cache", hit)
		if jpegPage {
			opdsJPEG(c, data)
			return
		}
		c.Data(200, "image/webp", data)
	}
}
