package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// An epoch prevents a render started before Clear from repopulating Redis.
type imageBackend interface {
	Get(context.Context, string) ([]byte, string, error)
	Set(context.Context, string, string, []byte) error
	Clear(context.Context) error
	Close() error
}

type redisImages struct {
	client       *redis.Client
	mu           sync.Mutex
	retryAt      time.Time
	resetPending bool
}

func imageBackendFromEnv(getenv func(string) string) (imageBackend, error) {
	kind := strings.ToLower(strings.TrimSpace(getenv("CACHE_BACKEND_TYPE")))
	if kind == "" || kind == "memory" {
		return nil, nil
	}
	if kind != "redis" {
		return nil, errors.New("CACHE_BACKEND_TYPE 只支持 memory 或 redis")
	}
	raw := getenv("CACHE_BACKEND_URL")
	if raw == "" {
		return nil, errors.New("redis 缓存需要配置 CACHE_BACKEND_URL")
	}
	options, err := redis.ParseURL(raw)
	if err != nil {
		return nil, errors.New("CACHE_BACKEND_URL 格式无效")
	}
	options.DialTimeout = 200 * time.Millisecond
	options.ReadTimeout = 200 * time.Millisecond
	options.WriteTimeout = 200 * time.Millisecond
	options.PoolTimeout = 200 * time.Millisecond
	options.MaxRetries = -1
	options.ContextTimeoutEnabled = true
	return &redisImages{client: redis.NewClient(options)}, nil
}

const redisEpochKey = "comicshelf:images:v1:epoch"
const redisImagePrefix = "comicshelf:images:v1:"
const redisImageLimit = 8 << 20

func epoch() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Called with mu held. Do not rehydrate old entries after a failed Clear.
func (r *redisImages) ready(ctx context.Context) error {
	if time.Now().Before(r.retryAt) {
		return errors.New("Redis 暂不可用，使用本机缓存")
	}
	if r.resetPending {
		token, err := epoch()
		if err != nil {
			return err
		}
		if err = r.client.Set(ctx, redisEpochKey, token, 0).Err(); err != nil {
			return r.failed()
		}
		r.resetPending = false
	}
	return nil
}
func (r *redisImages) failed() error {
	r.retryAt = time.Now().Add(30 * time.Second)
	return errors.New("Redis 暂不可用，使用本机缓存")
}
func (r *redisImages) Get(parent context.Context, key string) ([]byte, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	if err := r.ready(ctx); err != nil {
		return nil, "", err
	}
	seed, err := epoch()
	if err != nil {
		return nil, "", err
	}
	result, err := r.client.Eval(ctx, `
local token = redis.call('GET', KEYS[1])
if not token then token = ARGV[1]; redis.call('SET', KEYS[1], token) end
local key = ARGV[2] .. token .. ':' .. ARGV[3]
if redis.call('STRLEN', key) > tonumber(ARGV[4]) then return {token, ''} end
return {token, redis.call('GET', key) or ''}
`, []string{redisEpochKey}, seed, redisImagePrefix, key, redisImageLimit).Slice()
	if err != nil || len(result) != 2 {
		return nil, "", r.failed()
	}
	token, ok := result[0].(string)
	data, dataOK := result[1].(string)
	if !ok || !dataOK {
		return nil, "", r.failed()
	}
	return []byte(data), token, nil
}
func (r *redisImages) Set(parent context.Context, key, token string, data []byte) error {
	if token == "" || len(data) > redisImageLimit {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	if err := r.ready(ctx); err != nil {
		return err
	}
	err := r.client.Eval(ctx, `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('SET', ARGV[2] .. ARGV[1] .. ':' .. ARGV[3], ARGV[4], 'EX', 86400)
  return 1
end
return 0
`, []string{redisEpochKey}, token, redisImagePrefix, key, data).Err()
	if err != nil {
		return r.failed()
	}
	return nil
}
func (r *redisImages) Clear(parent context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resetPending = true
	r.retryAt = time.Time{}
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	return r.ready(ctx)
}
func (r *redisImages) Close() error { return r.client.Close() }
