package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// One short-lived ticket covers a single volume version in this login session.
func pageTicket(key string, login []byte, version string, expiry int64) string {
	mac := hmac.New(sha256.New, []byte(key))
	fmt.Fprintf(mac, "page/v1/%x/%s/%d", login, version, expiry)
	return strconv.FormatInt(expiry, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a api) pageKey(c *gin.Context) string {
	if c.GetBool("token") {
		return ""
	}
	var key string
	if a.pool.QueryRow(c.Request.Context(), `SELECT page_key::text FROM asset_cdn WHERE page_enabled`).Scan(&key) != nil {
		return ""
	}
	return key
}

func validPageTicket(ticket, key string, login []byte, version string, now int64) bool {
	stamp, _, ok := strings.Cut(ticket, ".")
	expiry, err := strconv.ParseInt(stamp, 10, 64)
	return key != "" && ok && err == nil && now < expiry && hmac.Equal([]byte(ticket), []byte(pageTicket(key, login, version, expiry)))
}

func (a api) addPageTicket(c *gin.Context, book, source map[string]any) {
	if source["format"] == "EPUB" {
		return
	}
	if key := a.pageKey(c); key != "" {
		version := fmt.Sprintf("%s/%v", source["id"], source["media_version"])
		book["page_ticket"] = pageTicket(key, session(c), version, time.Now().Add(10*time.Minute).Unix())
		c.Header("Cache-Control", "private, no-store")
	}
}
