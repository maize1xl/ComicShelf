package main

import (
	"comicshelf/internal/db"
	"context"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Keep slow log storage off the request path. Only explicitly selected fields enter the queue.
var historyQueue = make(chan logEntry, 4096)
var missedEvents atomic.Uint64

func recordEvent(category, level, msg string) {
	liveLogs.add(logEntry{Time: time.Now(), Category: category, Level: level, Msg: msg})
}
func requestEvent(c *gin.Context) {
	start := time.Now()
	c.Next()
	path := c.FullPath()
	status := c.Writer.Status()
	kind := "系统"
	p := strings.TrimPrefix(path, "/api/v1")
	switch {
	case strings.HasPrefix(p, "/komga/"):
		kind = "Komga"
	case strings.HasPrefix(p, "/opds"):
		kind = "OPDS"
	case p == "/login" || p == "/logout" || strings.HasPrefix(p, "/oidc") || strings.HasPrefix(p, "/users/"):
		kind = "登录"
	case strings.HasPrefix(p, "/pt/") || strings.HasPrefix(p, "/search"):
		kind = "PT"
	case strings.HasPrefix(p, "/ai/"):
		kind = "AI"
	case strings.Contains(p, "ocr") || strings.Contains(p, "/text"):
		kind = "OCR"
	case strings.HasPrefix(p, "/notices/"):
		kind = "通知"
	case strings.Contains(p, "/pages/") || strings.Contains(p, "/cover") || strings.HasPrefix(p, "/books/"):
		kind = "阅读"
	case strings.HasPrefix(p, "/tasks/") && c.Request.Method == "POST":
		kind = "扫描"
	case strings.HasPrefix(p, "/operations/log"):
		return
	case status < 400 && (c.Request.Method == "GET" || path == ""):
		return
	case path == "":
		return
	}
	level := "INFO"
	if status >= 500 {
		level = "ERROR"
	} else if status >= 400 {
		level = "WARN"
	}
	method := c.Request.Method
	switch method {
	case "GET", "POST", "PUT", "DELETE", "HEAD", "PATCH":
	default:
		method = "HTTP"
	}
	row := logEntry{Category: kind, Time: time.Now(), Level: level, Msg: fmt.Sprintf("%s %s · %d", method, path, status), Counts: map[string]int64{"elapsed_ms": time.Since(start).Milliseconds()}, Device: c.GetString("device")}
	if v, ok := c.Get("admin"); ok {
		if u, ok := v.(db.AdminRow); ok {
			row.Actor = u.ID.String()
		}
	}
	if kind == "扫描" && validUUID(c.Param("id")) {
		row.Task = c.Param("id")
	}
	liveLogs.add(row)
}
func writeEvents(pool *pgxpool.Pool, batch []logEntry) error {
	ctx, done := context.WithTimeout(context.Background(), 3*time.Second)
	defer done()
	_, e := pool.CopyFrom(ctx, pgx.Identifier{"app_events"}, []string{"occurred", "category", "level", "message", "actor", "device", "task", "details"}, pgx.CopyFromSlice(len(batch), func(i int) ([]any, error) {
		v := batch[i]
		var actor, device pgtype.UUID
		if validUUID(v.Actor) {
			_ = actor.Scan(v.Actor)
		}
		if validUUID(v.Device) {
			_ = device.Scan(v.Device)
		}
		return []any{v.Time, v.Category, v.Level, v.Msg, actor, device, v.Task, v}, nil
	}))
	return e
}
func pruneEvents(pool *pgxpool.Pool) {
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	_, _ = pool.Exec(ctx, `DELETE FROM app_events WHERE occurred<now()-make_interval(days=>(SELECT retention FROM nas_settings))`)
}
func startHistory(pool *pgxpool.Pool) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		clean := time.NewTicker(time.Hour)
		defer clean.Stop()
		pruneEvents(pool)
		batch := make([]logEntry, 0, 128)
		flush := func() {
			if len(batch) > 0 {
				if writeEvents(pool, batch) != nil {
					missedEvents.Add(uint64(len(batch)))
				}
				batch = batch[:0]
			}
		}
		for {
			select {
			case v := <-historyQueue:
				batch = append(batch, v)
				if len(batch) >= 128 {
					flush()
				}
			case <-tick.C:
				flush()
			case <-clean.C:
				pruneEvents(pool)
			case <-stop:
				for n := len(historyQueue); n > 0; n-- {
					batch = append(batch, <-historyQueue)
				}
				flush()
				return
			}
		}
	}()
	return func() { recordEvent("系统", "INFO", "ComicShelf 正在关闭"); close(stop); <-done }
}
func (a api) eventHistory(c *gin.Context) {
	ctx := c.Request.Context()
	var days int
	if c.Request.Method == "PUT" {
		var in struct {
			Days int `json:"days"`
		}
		if c.ShouldBindJSON(&in) != nil || in.Days < 1 || in.Days > 90 {
			fail(c, 400, "保留时间应为 1 至 90 天")
			return
		}
		_, e := a.pool.Exec(ctx, `UPDATE nas_settings SET retention=$1`, in.Days)
		if !failed(c, e) {
			c.Status(204)
		}
		return
	}
	if failed(c, a.pool.QueryRow(ctx, `SELECT retention FROM nas_settings`).Scan(&days)) {
		return
	}
	var from, to *time.Time
	for k, target := range map[string]**time.Time{"from": &from, "to": &to} {
		if raw := c.Query(k); raw != "" {
			v, e := time.Parse(time.RFC3339, raw)
			if e != nil {
				fail(c, 400, "时间格式无效")
				return
			}
			*target = &v
		}
	}
	if from != nil && to != nil && from.After(*to) || len(c.Query("q")) > 300 {
		fail(c, 400, "请检查时间范围或关键词长度")
		return
	}
	limit := 300
	download := c.Query("download") == "1"
	if download {
		limit = 10000
	}
	before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
	rows, e := a.pool.Query(ctx, `SELECT id,details FROM app_events WHERE ($1='' OR category=$1) AND ($2='' OR level=$2) AND ($3::timestamptz IS NULL OR occurred>=$3) AND ($4::timestamptz IS NULL OR occurred<=$4) AND ($5='' OR strpos(lower(message||' '||task||' '||coalesce(details->>'note','')),lower($5))>0) AND ($6::bigint=0 OR id<$6) ORDER BY id DESC LIMIT $7`, c.Query("category"), c.Query("level"), from, to, strings.TrimSpace(c.Query("q")), before, limit)
	if failed(c, e) {
		return
	}
	items, e := pgx.CollectRows(rows, func(r pgx.CollectableRow) (logEntry, error) {
		var id uint64
		var v logEntry
		e := r.Scan(&id, &v)
		v.ID = id
		return v, e
	})
	if failed(c, e) {
		return
	}
	if download {
		c.Header("Content-Disposition", `attachment; filename="comicshelf-events.json"`)
		c.JSON(200, items)
		return
	}
	c.JSON(200, gin.H{"items": items, "days": days, "lost": missedEvents.Load()})
}
