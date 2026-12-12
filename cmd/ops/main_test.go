package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"comicshelf"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestEncryptedBackup(t *testing.T) {
	key := strings.Repeat("ab", 32)
	original := make([]byte, 2*chunkSize+17)
	_, _ = rand.Read(original)
	for _, plain := range [][]byte{nil, original, original[:chunkSize]} {
		var encrypted, restored bytes.Buffer
		if err := sealBackup(&encrypted, bytes.NewReader(plain), key); err != nil {
			t.Fatal(err)
		}
		if err := openBackup(&restored, bytes.NewReader(encrypted.Bytes()), key); err != nil || !bytes.Equal(plain, restored.Bytes()) {
			t.Fatal("round trip", err)
		}
		if err := openBackup(&restored, bytes.NewReader(encrypted.Bytes()), strings.Repeat("cd", 32)); err == nil {
			t.Fatal("wrong key accepted")
		}
		b := encrypted.Bytes()
		if err := openBackup(&restored, bytes.NewReader(b[:len(b)-1]), key); err == nil {
			t.Fatal("truncation accepted")
		}
		altered := append([]byte(nil), b...)
		altered[len(altered)-1] ^= 1
		if err := openBackup(&restored, bytes.NewReader(altered), key); err == nil {
			t.Fatal("corruption accepted")
		}
		if err := openBackup(&restored, bytes.NewReader(append(b, 1)), key); err == nil {
			t.Fatal("trailing data accepted")
		}
	}
}
func TestClientCredentials(t *testing.T) {
	t.Setenv("COMICSHELF_BACKUP_KEY", "must-not-leak")
	safe, env, err := clientConfig("postgres://reader:p%40ss@localhost:5432/comics?sslmode=disable")
	if err != nil || strings.Contains(safe, "p%40ss") || strings.Contains(strings.Join(env, "\n"), "must-not-leak") {
		t.Fatal("credential isolation", err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "PGPASSWORD=p@ss") {
		t.Fatal("missing child credential")
	}
}

// Uses disposable databases only; never restores into the provided maintenance DB.
func TestNativeRestore(t *testing.T) {
	raw := os.Getenv("COMICSHELF_OPS_TEST_URL")
	if raw == "" {
		t.Skip("set COMICSHELF_OPS_TEST_URL for isolated native backup/restore rehearsal")
	}
	bin := os.Getenv("COMICSHELF_PG_BIN")
	ctx := t.Context()
	control, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal("maintenance database unavailable")
	}
	defer control.Close(context.Background())
	prefix := "cs_restore_" + strings.ToLower(rand.Text())
	sourceName, targetName := prefix+"_src", prefix+"_dst"
	for _, name := range []string{sourceName, targetName} {
		if _, err = control.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE template0"); err != nil {
			t.Fatal(err)
		}
		defer control.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	}
	databaseURL := func(name string) string {
		u, e := url.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		u.Path = "/" + name
		return u.String()
	}
	src, err := pgx.Connect(ctx, databaseURL(sourceName))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(databaseURL(sourceName))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB := stdlib.OpenDB(*cfg)
	goose.SetBaseFS(comicshelf.Assets)
	if err = goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err = goose.UpContext(ctx, sqlDB, "migrations"); err != nil {
		t.Fatal(err)
	}
	sqlDB.Close()
	_, err = src.Exec(ctx, `CREATE TABLE preserve(id int PRIMARY KEY, value text); INSERT INTO preserve VALUES(1,'中文配置与原记录'),(2,'sample secret'); INSERT INTO users(username,password_hash,is_admin) VALUES('restore_fixture','fixture-hash',true); UPDATE system_settings SET owner_id=(SELECT id FROM users LIMIT 1),site_name='恢复测试漫画馆'; INSERT INTO user_sessions(user_id,digest,expires_at) SELECT id,decode('aabbcc','hex'),now()+interval '1 day' FROM users; UPDATE pt_settings SET password='fixture-only-secret',downloader_url='http://127.0.0.1:1';`)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func(c *pgx.Conn) map[string]string {
		rows, e := c.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename`)
		if e != nil {
			t.Fatal(e)
		}
		names, e := pgx.CollectRows(rows, pgx.RowTo[string])
		if e != nil {
			t.Fatal(e)
		}
		result := map[string]string{}
		for _, name := range names {
			var hash string
			if e = c.QueryRow(ctx, `SELECT md5(coalesce(string_agg(to_jsonb(t)::text,',' ORDER BY to_jsonb(t)::text),'')) FROM `+pgx.Identifier{"public", name}.Sanitize()+` t`).Scan(&hash); e != nil {
				t.Fatal(e)
			}
			result[name] = hash
		}
		return result
	}
	before := snapshot(src)
	src.Close(ctx)
	backup := filepath.Join(t.TempDir(), "rehearsal.csbackup")
	key := strings.Repeat("12", 32)
	if err = takeBackup(ctx, databaseURL(sourceName), key, bin, backup); err != nil {
		t.Fatal(err)
	}
	if err = takeBackup(ctx, databaseURL(sourceName), key, bin, backup); err == nil {
		t.Fatal("existing backup overwritten")
	}
	if err = restoreBackup(ctx, databaseURL(targetName), strings.Repeat("34", 32), bin, backup); err == nil {
		t.Fatal("wrong key restored")
	}
	if err = restoreBackup(ctx, databaseURL(targetName), key, bin, backup); err != nil {
		t.Fatal(err)
	}
	dst, err := pgx.Connect(ctx, databaseURL(targetName))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close(context.Background())
	after := snapshot(dst)
	if len(before) != len(after) {
		t.Fatal("restored table count mismatch")
	}
	for name, hash := range before {
		if after[name] != hash {
			t.Fatal("restored row mismatch", name)
		}
	}
	t.Logf("verified all rows in %d restored application tables", len(before))
	var value string
	var count int
	if err = dst.QueryRow(ctx, `SELECT value FROM preserve WHERE id=1`).Scan(&value); err != nil || value != "中文配置与原记录" {
		t.Fatal(value, err)
	}
	if err = restoreBackup(ctx, databaseURL(targetName), key, bin, backup); err == nil {
		t.Fatal("nonempty restore accepted")
	}
	if err = dst.QueryRow(ctx, `SELECT count(*) FROM preserve`).Scan(&count); err != nil || count != 2 {
		t.Fatal("existing data changed", err)
	}
}
