package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"comicshelf"
	"comicshelf/internal/config"
	"comicshelf/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const appVersion = "0.15.2"
const schemaVersion = 30
const migrationLock int64 = 318704011

func open(ctx context.Context, url, key string) (*pgxpool.Pool, error) {
	if url == "" {
		return nil, errors.New("需要 COMICSHELF_DATABASE_URL")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("数据库连接参数无效")
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "ComicShelf"
	if cfg.MaxConns < 2 {
		cfg.MaxConns = 2
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("数据库连接参数无效")
	}
	lock, err := pool.Acquire(ctx)
	if err != nil {
		pool.Close()
		return nil, errors.New("数据库连接失败")
	}
	if _, err = lock.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLock); err != nil {
		_ = lock.Conn().Close(context.Background())
		lock.Release()
		pool.Close()
		return nil, errors.New("无法取得迁移锁")
	}
	releaseLock := func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := lock.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, migrationLock); err != nil {
			_ = lock.Conn().Close(context.Background())
		}
		lock.Release()
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	goose.SetBaseFS(comicshelf.Assets)
	err = goose.SetDialect("postgres")
	if err == nil {
		var version int64
		version, err = goose.GetDBVersionContext(ctx, sqlDB)
		if err == nil && version > schemaVersion {
			err = errors.New("数据库版本高于程序版本，禁止降级启动")
		}
		if err == nil {
			err = goose.UpContext(ctx, sqlDB, "migrations")
		}
	}
	sqlDB.Close()
	releaseLock()
	if err != nil {
		pool.Close()
		return nil, errors.New("连接或迁移失败，请核对连接、权限及数据库版本；不要覆盖恢复现有数据库")
	}
	ready, err := db.New(pool).Initialized(ctx)
	if err != nil {
		pool.Close()
		return nil, errors.New("无法读取初始化状态")
	}
	if !ready && len(key) < 16 {
		pool.Close()
		return nil, errors.New("首次启动需设置至少 16 字节的 COMICSHELF_SETUP_KEY")
	}
	if err := (api{pool: pool}).initializeShelf(ctx); err != nil {
		pool.Close()
		return nil, errors.New("作品模型初始化失败，原来源索引已保留")
	}
	return pool, nil
}
func run() error {
	if _, err := proxyAddresses(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	key := os.Getenv("COMICSHELF_SETUP_KEY")
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	database, err := config.DatabaseFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	databaseURL, err := database.PostgreSQLURL()
	if err != nil {
		return err
	}
	cache, err := imageBackendFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if cache != nil {
		defer cache.Close()
	}
	pool, err := open(startup, databaseURL, key)
	if err != nil {
		return err
	}
	defer pool.Close()
	defer startHistory(pool)()
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); (api{pool: pool}).runTasks(workerCtx) }()
	ptDone := make(chan struct{})
	go func() { defer close(ptDone); (api{pool: pool}).runPT(workerCtx) }()
	aiDone := make(chan struct{})
	go func() {
		defer close(aiDone)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-tick.C:
				(api{pool: pool}).aiTick(workerCtx)
			}
		}
	}()
	pushDone := make(chan struct{})
	go func() { defer close(pushDone); (api{pool: pool}).runPush(workerCtx) }()
	textDone := make(chan struct{})
	go func() { defer close(textDone); (api{pool: pool}).runBookText(workerCtx) }()
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); (api{pool: pool}).runWatchers(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-ptDone
		<-aiDone
		<-pushDone
		<-watchDone
		<-textDone
	}()
	addr := os.Getenv("COMICSHELF_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: addr, Handler: routerWithCache(pool, key, cache), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	slog.Info("ComicShelf", "version", appVersion, "addr", addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
func healthcheck() error {
	addr := os.Getenv("COMICSHELF_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("invalid listen address")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/health")
	if err != nil {
		return errors.New("readiness check failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("service is not ready")
	}
	return nil
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version":
			fmt.Println("ComicShelf", appVersion)
			return
		case "--healthcheck":
			if healthcheck() != nil {
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintln(os.Stderr, "Supported options: --version, --healthcheck")
			os.Exit(2)
		}
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.MultiWriter(os.Stderr, &liveLogs), nil)))
	if err := run(); err != nil {
		slog.Error("启动失败", "error", err)
		os.Exit(1)
	}
}
