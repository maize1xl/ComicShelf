package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
)

var bootTime = time.Now()
var diagnosticSlot = make(chan struct{}, 1)

func (a api) operations(g *gin.RouterGroup) {
	g.GET("/operations", func(c *gin.Context) {
		select {
		case diagnosticSlot <- struct{}{}:
			defer func() { <-diagnosticSlot }()
		default:
			fail(c, 429, "诊断正在运行，请稍后刷新")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		var schema int
		if failed(c, a.pool.QueryRow(ctx, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&schema)) {
			return
		}
		media := map[string]any{"available": false}
		script := filepath.Join("cmd", "media", "check.cjs")
		if _, err := os.Stat(script); err != nil {
			script = filepath.Join("..", "..", script)
		}
		cmd := exec.CommandContext(ctx, "node", script)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir()}
		if data, err := cmd.Output(); err == nil && len(data) < 8192 {
			var info map[string]any
			if json.Unmarshal(data, &info) == nil {
				media = info
				media["available"] = true
			}
		}
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		cache := a.images.cacheMonitor(ctx)
		if settings, err := a.q.Settings(ctx); err == nil {
			cache["memory_limit_bytes"] = int64(settings.MemoryMb) << 20
		}
		queue := gin.H{}
		var queued, running, failedTasks int64
		if err := a.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state='queued'),count(*) FILTER(WHERE state='running'),count(*) FILTER(WHERE state='failed') FROM scan_tasks`).Scan(&queued, &running, &failedTasks); err == nil {
			queue = gin.H{"queued": queued, "running": running, "failed": failedTasks}
		}
		c.JSON(200, gin.H{"version": appVersion, "schema_version": schema, "uptime_seconds": int64(time.Since(bootTime).Seconds()), "go_version": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH, "heap_bytes": memory.HeapAlloc, "heap_inuse_bytes": memory.HeapInuse, "gc_cycles": memory.NumGC, "goroutines": runtime.NumGoroutine(), "database": a.databaseMonitor(), "cache": cache, "queue": queue, "checked_at": time.Now().UTC(), "media": media, "backup": gin.H{"format": "CSBACKUP1 / AES-256-GCM", "restore_policy": "empty-database-only", "schema_maximum": schemaVersion}})
	})
}
