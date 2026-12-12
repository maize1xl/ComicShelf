package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/image/draw"
	"image"
	"image/png"
)

func normalizeBackground(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 8<<20 {
		return nil, errors.New("背景图片须为8MiB以内的JPEG、PNG或WebP")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") {
		return nil, errors.New("仅支持有效的JPEG、PNG或WebP图片")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
		return nil, errors.New("背景图片单边不能超过8192像素，总像素不能超过1600万")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("背景图片损坏或无法读取")
	}
	width, height := cfg.Width, cfg.Height
	if width > 2560 || height > 2560 {
		if width >= height {
			height = max(1, height*2560/width)
			width = 2560
		} else {
			width = max(1, width*2560/height)
			height = 2560
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil || out.Len() > 8<<20 {
		return nil, errors.New("背景图片处理后过大，请降低图片尺寸或复杂度")
	}
	return out.Bytes(), nil
}

func (a api) backgrounds(g *gin.RouterGroup) {
	g.GET("/appearance/background", func(c *gin.Context) {
		var revision int64
		var custom bool
		var opacity int
		err := a.pool.QueryRow(c.Request.Context(), `SELECT revision,image_data IS NOT NULL,opacity FROM system_background WHERE singleton`).Scan(&revision, &custom, &opacity)
		if !failed(c, err) {
			c.JSON(200, gin.H{"revision": revision, "custom": custom, "opacity": opacity})
		}
	})
	g.GET("/appearance/background/image", func(c *gin.Context) {
		var data []byte
		err := a.pool.QueryRow(c.Request.Context(), `SELECT image_data FROM system_background WHERE singleton`).Scan(&data)
		if failed(c, err) {
			return
		}
		if len(data) == 0 {
			c.Status(404)
			return
		}
		c.Data(200, "image/png", data)
	})
	g.PUT("/settings/background", func(c *gin.Context) {
		var v struct {
			Image    string `json:"image"`
			Remove   bool   `json:"remove"`
			Revision int64  `json:"revision"`
			Opacity  *int   `json:"opacity"`
		}
		if c.ShouldBindJSON(&v) != nil || v.Revision < 1 || len(v.Image) > base64.StdEncoding.EncodedLen(8<<20) || (v.Remove && v.Image != "") || (v.Opacity != nil && (*v.Opacity < 0 || *v.Opacity > 100)) || (!v.Remove && v.Image == "" && v.Opacity == nil) {
			fail(c, 400, "无效背景设置请求")
			return
		}
		var data []byte
		if v.Image != "" {
			raw, err := base64.StdEncoding.DecodeString(v.Image)
			if err != nil {
				fail(c, 400, "图片编码无效")
				return
			}
			data, err = normalizeBackground(raw)
			if err != nil {
				fail(c, 400, err.Error())
				return
			}
		}
		var revision int64
		var custom bool
		var opacity int
		if v.Remove {
			value := 35
			v.Opacity = &value
		}
		err := a.pool.QueryRow(c.Request.Context(), `UPDATE system_background SET image_data=CASE WHEN $3 THEN $1 ELSE image_data END,opacity=coalesce($4,opacity),revision=revision+1,updated_at=now() WHERE singleton AND revision=$2 RETURNING revision,image_data IS NOT NULL,opacity`, data, v.Revision, v.Remove || v.Image != "", v.Opacity).Scan(&revision, &custom, &opacity)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(c, 409, "背景已被其他管理员更新，请重新加载后再保存")
			return
		}
		if !failed(c, err) {
			c.JSON(200, gin.H{"revision": revision, "custom": custom, "opacity": opacity})
		}
	})
}
