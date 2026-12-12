package main

import (
	"comicshelf/internal/db"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// Only use a dedicated disposable Redis database, such as the CI service.
func TestRedisService(t *testing.T) {
	raw := os.Getenv("COMICSHELF_TEST_REDIS_URL")
	if raw == "" {
		t.Skip("set COMICSHELF_TEST_REDIS_URL for the dedicated Redis service")
	}
	backend, err := imageBackendFromEnv(func(k string) string {
		if k == "CACHE_BACKEND_TYPE" {
			return "redis"
		}
		return raw
	})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	ctx := t.Context()
	key, err := epoch()
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := backend.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = backend.Set(ctx, key, token, []byte("service-test")); err != nil {
		t.Fatal(err)
	}
	got, _, err := backend.Get(ctx, key)
	if err != nil || string(got) != "service-test" {
		t.Fatal("real Redis roundtrip failed")
	}
	cc := newImageCache("")
	cc.backend = backend
	status := cc.cacheMonitor(ctx)
	if status["connected"] != true || status["version"] == "" || status["redis_memory_bytes"] == nil {
		t.Fatal("Redis monitoring failed")
	}
	if err = backend.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	got, _, err = backend.Get(ctx, key)
	if err != nil || len(got) != 0 {
		t.Fatal("real Redis epoch invalidation failed")
	}
}

func TestCacheBackendConfiguration(t *testing.T) {
	for _, kind := range []string{"", "memory"} {
		backend, err := imageBackendFromEnv(func(k string) string {
			if k == "CACHE_BACKEND_TYPE" {
				return kind
			}
			return "not-a-URL"
		})
		if err != nil || backend != nil {
			t.Fatal("memory must not connect to Redis")
		}
	}
	backend, err := imageBackendFromEnv(func(k string) string {
		if k == "CACHE_BACKEND_TYPE" {
			return "redis"
		}
		return "redis://:private-value@bad:invalid"
	})
	if backend != nil || err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("URL validation must redact credentials")
	}
}

func TestRedisImagesEpochAndFallback(t *testing.T) {
	server := miniredis.RunT(t)
	backend, err := imageBackendFromEnv(func(k string) string {
		if k == "CACHE_BACKEND_TYPE" {
			return "redis"
		}
		return "redis://" + server.Addr() + "/1"
	})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	r := backend.(*redisImages)
	ctx := context.Background()
	data, token, err := r.Get(ctx, "one")
	if err != nil || len(data) != 0 || token == "" {
		t.Fatal("initial miss must provide epoch")
	}
	if err = r.Set(ctx, "one", token, []byte("payload")); err != nil {
		t.Fatal(err)
	}
	data, _, err = r.Get(ctx, "one")
	if err != nil || string(data) != "payload" {
		t.Fatal("Redis cache roundtrip failed")
	}
	if err = r.client.Set(ctx, "other-app", "keep", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err = r.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Set(ctx, "one", token, []byte("stale")); err != nil {
		t.Fatal(err)
	}
	data, next, err := r.Get(ctx, "one")
	if err != nil || len(data) != 0 || next == token {
		t.Fatal("stale render repopulated cleared cache")
	}
	if got := r.client.Get(ctx, "other-app").Val(); got != "keep" {
		t.Fatal("clear touched another application's keys")
	}
	if err = r.Set(ctx, "one", next, []byte("new")); err != nil {
		t.Fatal(err)
	}
	server.FastForward(25 * time.Hour)
	data, _, err = r.Get(ctx, "one")
	if err != nil || len(data) != 0 {
		t.Fatal("Redis entry did not expire")
	}
	server.Close()
	started := time.Now()
	if _, _, err = r.Get(ctx, "offline"); err == nil {
		t.Fatal("expected unavailable Redis")
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("Redis failure blocked too long")
	}
	if err = r.Clear(ctx); err == nil || !r.resetPending {
		t.Fatal("failed clear must disable old remote entries")
	}
	cache := newImageCache("")
	cache.backend = r
	settings := db.SettingsRow{Revision: 1, MemoryMb: 1, Workers: 1}
	calls := 0
	load := func() ([]byte, error) { calls++; return []byte("rendered fallback"), nil }
	got, hit, err := cache.get(ctx, "offline-image", settings, load)
	if err != nil || string(got) != "rendered fallback" || hit != "miss" || cache.redisErrors != 1 {
		t.Fatal("Redis failure interrupted rendering")
	}
	_, hit, err = cache.get(ctx, "offline-image", settings, load)
	if err != nil || hit != "memory" || calls != 1 {
		t.Fatal("local memory fallback did not retain image")
	}
}
