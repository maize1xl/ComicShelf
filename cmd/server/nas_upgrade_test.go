package main

import (
	"comicshelf"
	"crypto/rand"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestNASUpgrade(t *testing.T) {
	raw := os.Getenv("COMICSHELF_TEST_URL")
	if raw == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	conn, e := pgx.Connect(ctx, raw)
	must(e)
	defer conn.Close(ctx)
	schema := "cs_upgrade_" + strings.ToLower(rand.Text())
	_, e = conn.Exec(ctx, "CREATE SCHEMA "+schema)
	must(e)
	defer conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	u, e := url.Parse(raw)
	must(e)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	cfg, e := pgx.ParseConfig(u.String())
	must(e)
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	goose.SetBaseFS(comicshelf.Assets)
	must(goose.SetDialect("postgres"))
	must(goose.UpToContext(ctx, db, "migrations", 28))
	_, e = db.ExecContext(ctx, `WITH l AS (INSERT INTO libraries(name) VALUES('test') RETURNING id),r AS (INSERT INTO library_roots(library_id,root_path) SELECT id,'/temporary' FROM l RETURNING id) INSERT INTO scan_tasks(root_id,trigger) SELECT id,'manual' FROM r`)
	must(e)
	must(goose.UpToContext(ctx, db, "migrations", 29))
	p, e := open(ctx, u.String(), rand.Text())
	must(e)
	defer p.Close()
	var ready bool
	must(p.QueryRow(ctx, `SELECT NOT paused AND available_at<=now() AND state='queued' AND scan->>'mode'='quick' AND retention=14 FROM scan_tasks CROSS JOIN nas_settings`).Scan(&ready))
	if !ready {
		t.Fatal("legacy queue changed")
	}
	a := api{pool: p}
	j, e := a.claimScan(ctx)
	must(e)
	if j == nil {
		t.Fatal("old queued task not claimed")
	}
	_, e = p.Exec(ctx, `UPDATE scan_tasks SET lease_until=now()-interval '1 minute'`)
	must(e)
	next, e := a.claimScan(ctx)
	must(e)
	if next != nil {
		t.Fatal("recovery delay ignored")
	}
	must(p.QueryRow(ctx, `SELECT state='queued' AND available_at>now() AND lease_token IS NULL FROM scan_tasks`).Scan(&ready))
	if !ready {
		t.Fatal("expired task not fenced")
	}
	_, e = p.Exec(ctx, `UPDATE nas_settings SET scan=scan||'{"workers":2}'`)
	must(e)
	_, e = p.Exec(ctx, `WITH roots AS (INSERT INTO library_roots(library_id,root_path) SELECT id,'/test/'||n FROM libraries CROSS JOIN generate_series(1,3) n RETURNING id) INSERT INTO scan_tasks(root_id,trigger) SELECT id,'manual' FROM roots`)
	must(e)
	one, e := a.claimScan(ctx)
	must(e)
	two, e := a.claimScan(ctx)
	must(e)
	three, e := a.claimScan(ctx)
	must(e)
	if one == nil || two == nil || one.Root == two.Root || three != nil {
		t.Fatal("unexpected parallel claims")
	}

}
