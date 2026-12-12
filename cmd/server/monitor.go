package main

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func (a api) databaseMonitor() gin.H {
	pool := a.pool.Stat()
	cfg := a.pool.Config()
	usage := float64(0)
	if pool.MaxConns() > 0 {
		usage = float64(pool.AcquiredConns()) * 100 / float64(pool.MaxConns())
	}
	return gin.H{
		"type": "PostgreSQL", "ready": true,
		"address": net.JoinHostPort(cfg.ConnConfig.Host, strconv.Itoa(int(cfg.ConnConfig.Port))),
		"name":    cfg.ConnConfig.Database, "pool_type": "pgxpool",
		"connections": pool.TotalConns(), "busy": pool.AcquiredConns(), "idle": pool.IdleConns(),
		"maximum": pool.MaxConns(), "usage_percent": usage,
		"max_lifetime_seconds": int64(cfg.MaxConnLifetime.Seconds()),
		"max_idle_seconds":     int64(cfg.MaxConnIdleTime.Seconds()),
		"wait_count":           pool.EmptyAcquireCount(), "cancelled_acquire_count": pool.CanceledAcquireCount(),
	}
}

func (cc *imageCache) cacheMonitor(ctx context.Context) gin.H {
	cc.mu.Lock()
	result := gin.H{
		"type": "memory", "connected": true, "fallback": false,
		"memory_bytes": cc.used, "memory_limit_bytes": int64(cc.settings.MemoryMb) << 20,
		"entries": len(cc.memory), "memory_hits": cc.memoryHits,
		"disk_hits": cc.diskHits, "redis_hits": cc.redisHits, "redis_errors": cc.redisErrors,
		"misses": cc.misses, "failures": cc.failures, "disk_bytes": cc.diskUsed, "disk_entries": len(cc.files), "rendering": cc.running,
	}
	backend := cc.backend
	cc.mu.Unlock()
	r, ok := backend.(*redisImages)
	if !ok {
		return result
	}
	result["type"] = "redis"
	options := r.client.Options()
	result["address"] = options.Addr
	result["database"] = options.DB
	check, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	if r.client.Ping(check).Err() != nil {
		result["connected"] = false
		result["fallback"] = true
		result["note"] = "Redis 连接不可用，阅读回退到本机缓存"
		return result
	}
	r.mu.Lock()
	result["fallback"] = r.resetPending || time.Now().Before(r.retryAt)
	r.mu.Unlock()
	info, err := r.client.Info(check, "server", "memory", "clients", "keyspace").Result()
	if err != nil || len(info) > 1<<20 {
		result["note"] = "已连接，监控指标不可用；请检查 Redis INFO 权限"
		return result
	}
	fields := map[string]string{}
	for _, line := range strings.Split(info, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if found {
			fields[key] = value
		}
	}
	result["version"] = fields["redis_version"]
	for out, field := range map[string]string{"redis_memory_bytes": "used_memory", "redis_memory_limit_bytes": "maxmemory", "clients": "connected_clients", "uptime_seconds": "uptime_in_seconds"} {
		if n, err := strconv.ParseInt(fields[field], 10, 64); err == nil {
			result[out] = n
		}
	}
	keyspace := fields["db"+strconv.Itoa(options.DB)]
	keys := int64(0)
	for _, part := range strings.Split(keyspace, ",") {
		if raw, found := strings.CutPrefix(part, "keys="); found {
			keys, _ = strconv.ParseInt(raw, 10, 64)
		}
	}
	result["keys"] = keys
	result["note"] = "内存、客户端和运行时长为 Redis 实例指标；键数量为所选逻辑库全部键"
	return result
}
