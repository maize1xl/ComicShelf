package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"comicshelf"
	"comicshelf/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func open(ctx context.Context, url, key string) (*pgxpool.Pool, error) {
	if url == "" {
		return nil, errors.New("需要 COMICSHELF_DATABASE_URL")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("数据库连接参数无效")
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "ComicShelf"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("数据库连接参数无效")
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	goose.SetBaseFS(comicshelf.Assets)
	err = goose.SetDialect("postgres")
	if err == nil {
		err = goose.UpContext(ctx, sqlDB, "migrations")
	}
	sqlDB.Close()
	if err != nil {
		pool.Close()
		return nil, errors.New("连接或迁移失败，请核对数据库连接和权限，升级失败请从备份恢复")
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	key := os.Getenv("COMICSHELF_SETUP_KEY")
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := open(startup, os.Getenv("COMICSHELF_DATABASE_URL"), key)
	if err != nil {
		return err
	}
	defer pool.Close()
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); (api{pool: pool}).runTasks(workerCtx) }()
	ptDone := make(chan struct{})
	go func() { defer close(ptDone); (api{pool: pool}).runPT(workerCtx) }()
	defer func() { stopWorker(); <-workerDone; <-ptDone }()
	addr := os.Getenv("COMICSHELF_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: addr, Handler: router(pool, key), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	slog.Info("ComicShelf v0.10.0", "addr", addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("启动失败", "error", err)
		os.Exit(1)
	}
}
