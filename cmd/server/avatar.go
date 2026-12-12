package main

import (
	"bytes"
	"comicshelf/internal/db"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"image"
	_ "image/jpeg"
	"image/png"
)

func normalizeAvatar(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 2<<20 {
		return nil, errors.New("头像文件限2MiB以内")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") {
		return nil, errors.New("仅支持有效的JPEG、PNG或WebP图片")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 || int64(config.Width)*int64(config.Height) > 4_000_000 {
		return nil, errors.New("头像尺寸不能超过4096像素或400万总像素")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("图片内容损坏或无法读取")
	}
	bounds := src.Bounds()
	size := min(bounds.Dx(), bounds.Dy())
	x := bounds.Min.X + (bounds.Dx()-size)/2
	y := bounds.Min.Y + (bounds.Dy()-size)/2
	dst := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, image.Rect(x, y, x+size, y+size), draw.Src, nil)
	var out bytes.Buffer
	if err = png.Encode(&out, dst); err != nil || out.Len() > 524288 {
		return nil, errors.New("头像处理失败")
	}
	return out.Bytes(), nil
}
func (a api) avatars(g *gin.RouterGroup) {
	g.GET("/account/avatar", func(c *gin.Context) {
		var data []byte
		err := a.pool.QueryRow(c.Request.Context(), `SELECT image_data FROM user_avatars WHERE user_id=$1`, c.MustGet("admin").(db.AdminRow).ID).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			c.Status(404)
			return
		}
		if failed(c, err) {
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(200, "image/png", data)
	})
	g.PUT("/account/avatar", func(c *gin.Context) {
		var v struct {
			Image  string `json:"image"`
			Remove bool   `json:"remove"`
		}
		if c.ShouldBindJSON(&v) != nil || len(v.Image) > base64.StdEncoding.EncodedLen(2<<20) || (v.Remove && v.Image != "") {
			fail(c, 400, "头像请求无效，图片限2MiB以内")
			return
		}
		id := c.MustGet("admin").(db.AdminRow).ID
		if v.Remove {
			if !failed(c, func() error {
				_, e := a.pool.Exec(c.Request.Context(), `DELETE FROM user_avatars WHERE user_id=$1`, id)
				return e
			}()) {
				c.JSON(200, gin.H{"avatar_version": ""})
			}
			return
		}
		raw, err := base64.StdEncoding.DecodeString(v.Image)
		if err != nil {
			fail(c, 400, "图片编码无效")
			return
		}
		data, err := normalizeAvatar(raw)
		if err != nil {
			fail(c, 400, err.Error())
			return
		}
		sum := sha256.Sum256(data)
		version := hex.EncodeToString(sum[:])
		_, err = a.pool.Exec(c.Request.Context(), `INSERT INTO user_avatars(user_id,image_data,revision) VALUES($1,$2,$3) ON CONFLICT(user_id) DO UPDATE SET image_data=excluded.image_data,revision=excluded.revision,updated_at=now()`, id, data, version)
		if !failed(c, err) {
			c.JSON(200, gin.H{"avatar_version": version})
		}
	})
}
