package main

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

// cs_static is a request hint only. Cache policy comes from the matched route.
var mediaKinds = map[string]string{
	"/sources/:id/cover":                     "cover",
	"/shelf/:id/cover":                       "cover",
	"/opds/sources/:id/cover":                "cover",
	"/sources/:id/pages/:page":               "page",
	"/sources/:id/parts/:part/images/:image": "epub-image",
	"/opds/sources/:id/file":                 "download",
	"/appearance/background/image":           "background",
	"/account/avatar":                        "avatar",
}

func mediaHeaders(c *gin.Context) {
	if c.Request.Method != http.MethodGet {
		return
	}
	kind := mediaKinds[strings.TrimPrefix(c.FullPath(), "/api/v1")]
	if kind == "" {
		return
	}
	c.Header("X-ComicShelf-Resource", kind)
	c.Header("CDN-Cache-Control", "no-store")
	c.Header("Vary", "Authorization, Cookie")
}

var versionedAsset = regexp.MustCompile(`^[^/]+-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

func assetHeaders(assets fs.FS) gin.HandlerFunc {
	return func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("filepath"), "/")
		info, err := fs.Stat(assets, name)
		if err != nil || !info.Mode().IsRegular() || name == "." {
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Header("X-ComicShelf-Resource", "asset")
		c.Header("Access-Control-Allow-Origin", "*")
		if versionedAsset.MatchString(name) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			c.Header("Cache-Control", "no-cache")
		}
	}
}
