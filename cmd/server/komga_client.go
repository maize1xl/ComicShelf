package main

import (
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// Koharia verifies that its LAN and public URLs reach the same server and
// account. Keep only temporary challenges, never arbitrary user settings.
func (a api) komgaClientRoutes(v readerRoutes) {
	type challenge struct{ user, name string }
	var mu sync.Mutex
	pending := make(map[challenge]time.Time)
	const prefix = "koharia.connection.verify.n"
	valid := regexp.MustCompile(`^koharia\.connection\.verify\.n[0-9a-f]{32}$`)
	settings := func(c *gin.Context) {
		user := c.MustGet("admin").(db.AdminRow).ID.String()
		var key string
		switch c.Request.Method {
		case http.MethodPatch:
			var changes map[string]struct{ Value string }
			if c.ShouldBindJSON(&changes) != nil || len(changes) != 1 {
				fail(c, 400, "校验参数无效")
				return
			}
			for k, item := range changes {
				if !valid.MatchString(k) || k != prefix+item.Value {
					fail(c, 400, "仅支持连接校验标记")
					return
				}
				key = k
			}
		case http.MethodDelete:
			var keys []string
			if c.ShouldBindJSON(&keys) != nil || len(keys) != 1 || !valid.MatchString(keys[0]) {
				fail(c, 400, "校验参数无效")
				return
			}
			key = keys[0]
		}
		now := time.Now()
		out := gin.H{}
		mu.Lock()
		for k, until := range pending {
			if !now.Before(until) {
				delete(pending, k)
				continue
			}
			if k.user == user {
				out[k.name] = gin.H{"value": strings.TrimPrefix(k.name, prefix)}
			}
		}
		id := challenge{user, key}
		if c.Request.Method == http.MethodPatch {
			if _, exists := pending[id]; !exists && (len(out) >= 16 || len(pending) >= 2048) {
				mu.Unlock()
				fail(c, 429, "连接校验过于频繁")
				return
			}
			pending[id] = now.Add(2 * time.Minute)
		} else if c.Request.Method == http.MethodDelete {
			delete(pending, id)
		}
		mu.Unlock()
		if key != "" {
			c.Status(204)
			return
		}
		c.JSON(200, out)
	}
	v.GET("/client-settings/user/list", settings)
	v.PATCH("/client-settings/user", settings)
	v.DELETE("/client-settings/user", settings)
	// Koharia fetches all filter options concurrently, including optional types.
	v.GET("/collections", func(c *gin.Context) {
		c.JSON(200, gin.H{"content": []gin.H{}, "empty": true, "first": true, "last": true, "totalElements": 0, "totalPages": 0})
	})
	for _, path := range []string{"/genres", "/publishers"} {
		v.GET(path, func(c *gin.Context) { c.JSON(200, []string{}) })
	}
	for _, field := range []string{"tags", "authors"} {
		v.GET("/"+field, func(c *gin.Context) {
			column := "unnest(t.tags)"
			if field == "authors" {
				column = "t.author"
			}
			query := `SELECT DISTINCT value FROM (SELECT ` + column + ` AS value ` + komgaFrom + ` WHERE t.merged_into IS NULL AND ` + scopeSQL(c, "t.root_id") + `) f WHERE value<>'' ORDER BY value`
			rows, err := a.pool.Query(c.Request.Context(), query, c.MustGet("admin").(db.AdminRow).ID)
			if failed(c, err) {
				return
			}
			values, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if failed(c, err) {
				return
			}
			if field == "authors" {
				authors := make([]gin.H, 0, len(values))
				for _, name := range values {
					authors = append(authors, gin.H{"name": name, "role": "writer"})
				}
				c.JSON(200, authors)
				return
			}
			if values == nil {
				values = []string{}
			}
			c.JSON(200, values)
		})
	}
}
