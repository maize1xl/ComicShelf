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
		pool := a.pool.Stat()
		c.JSON(200, gin.H{"version": appVersion, "schema_version": schema, "uptime_seconds": int64(time.Since(bootTime).Seconds()), "go_version": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH, "heap_bytes": memory.HeapAlloc, "goroutines": runtime.NumGoroutine(), "database": gin.H{"ready": true, "connections": pool.TotalConns(), "busy": pool.AcquiredConns(), "maximum": pool.MaxConns()}, "media": media, "backup": gin.H{"format": "CSBACKUP1 / AES-256-GCM", "restore_policy": "empty-database-only", "schema_maximum": schemaVersion}})
	})
}
