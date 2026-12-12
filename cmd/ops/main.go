// ComicShelf operations tool. It never modifies comic source directories.
package main

import (
	"comicshelf/internal/config"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const migrationLock int64 = 318704011

func clientConfig(raw string) (string, []string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", nil, errors.New("database URL must use postgres:// or postgresql://")
	}
	password := ""
	if u.User != nil {
		password, _ = u.User.Password()
		u.User = url.User(u.User.Username())
	}
	q := u.Query()
	if q.Has("password") {
		password = q.Get("password")
		q.Del("password")
	}
	u.RawQuery = q.Encode()
	env := []string{}
	for _, item := range os.Environ() {
		name := strings.ToUpper(strings.SplitN(item, "=", 2)[0])
		if !strings.HasPrefix(name, "PG") && !strings.HasPrefix(name, "COMICSHELF_") {
			env = append(env, item)
		}
	}
	env = append(env, "PGPASSWORD="+password, "PGCONNECT_TIMEOUT=10", "PGAPPNAME=ComicShelf-ops")
	return u.String(), env, nil
}
func pgCommand(ctx context.Context, bin, name, raw string, args ...string) (*exec.Cmd, error) {
	safe, env, err := clientConfig(raw)
	if err != nil {
		return nil, err
	}
	executable := name
	if bin != "" {
		executable = filepath.Join(bin, name)
	}
	cmd := exec.CommandContext(ctx, executable, append([]string{"--no-password", "--dbname", safe}, args...)...)
	cmd.Env = env
	// Native diagnostics can contain connection details. Return a bounded generic
	// error instead of forwarding stderr or the command line to users/logs.
	cmd.Stderr = io.Discard
	return cmd, nil
}
func connect(ctx context.Context, raw string) (*pgx.Conn, error) {
	if raw == "" {
		return nil, errors.New("database URL environment variable is required")
	}
	c, err := pgx.Connect(ctx, raw)
	if err != nil {
		return nil, errors.New("database connection failed")
	}
	return c, nil
}
func takeBackup(ctx context.Context, raw, key, bin, output string) error {
	if _, err := backupCipher(key); err != nil {
		return err
	}
	c, err := connect(ctx, raw)
	if err != nil {
		return err
	}
	defer c.Close(context.Background())
	var version int
	if err = c.QueryRow(ctx, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&version); err != nil || version < 1 || version > 15 {
		return errors.New("source is not a supported ComicShelf database")
	}
	if _, err = os.Lstat(output); err == nil || !os.IsNotExist(err) {
		return errors.New("output already exists or cannot be inspected")
	}
	f, err := os.OpenFile(output+".partial", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd, err := pgCommand(ctx, bin, "pg_dump", raw, "--format=custom", "--no-owner", "--no-privileges")
	if err != nil {
		return err
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return errors.New("pg_dump unavailable; configure --pg-bin with matching PostgreSQL client tools")
	}
	encryptErr := sealBackup(f, pipe, key)
	if encryptErr != nil {
		_ = cmd.Process.Kill()
	}
	commandErr := cmd.Wait()
	if encryptErr != nil {
		return encryptErr
	}
	if commandErr != nil {
		return errors.New("pg_dump failed; check client/server version and database permissions")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Link publishes without overwriting an existing destination on either OS.
	if err = os.Link(f.Name(), output); err != nil {
		return errors.New("cannot publish backup without overwrite; use a local filesystem supporting hard links")
	}
	fmt.Printf("Encrypted backup complete: %s (schema %d)\n", output, version)
	return nil
}
func emptyTarget(ctx context.Context, c *pgx.Conn) error {
	var occupied bool
	err := c.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname NOT LIKE 'pg_%' AND n.nspname<>'information_schema') OR EXISTS(SELECT FROM pg_namespace WHERE nspname NOT LIKE 'pg_%' AND nspname NOT IN ('public','information_schema')) OR EXISTS(SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public') OR EXISTS(SELECT FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname='public')`).Scan(&occupied)
	if err != nil {
		return errors.New("cannot inspect restore target")
	}
	if occupied {
		return errors.New("restore refused: target database is not empty")
	}
	return nil
}
func restoreBackup(ctx context.Context, raw, key, bin, input string) error {
	source, err := os.Open(input)
	if err != nil {
		return err
	}
	defer source.Close()
	tmp, err := os.CreateTemp("", "comicshelf-restore-*.dump")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err = openBackup(tmp, source, key); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	c, err := connect(ctx, raw)
	if err != nil {
		return err
	}
	defer c.Close(context.Background())
	if _, err = c.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLock); err != nil {
		return errors.New("restore lock unavailable")
	}
	// Connection close releases the lock even after cancellation.
	if err = emptyTarget(ctx, c); err != nil {
		return err
	}
	cmd, err := pgCommand(ctx, bin, "pg_restore", raw, "--single-transaction", "--exit-on-error", "--no-owner", "--no-privileges", tmp.Name())
	if err != nil {
		return err
	}
	if err = cmd.Run(); err != nil {
		return errors.New("pg_restore failed; its single transaction was rolled back; check client version and target privileges")
	}
	fmt.Println("Restore complete. Target remains offline; verify configuration, library paths and access before starting the server.")
	return nil
}
func runOps(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: comicshelf-ops backup --output FILE | verify --input FILE | restore --input FILE --confirm-empty")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	output := flags.String("output", "", "new encrypted backup path")
	input := flags.String("input", "", "encrypted backup path")
	bin := flags.String("pg-bin", "", "directory containing pg_dump and pg_restore")
	confirmed := flags.Bool("confirm-empty", false, "confirm restoration into an empty offline database")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	key := os.Getenv("COMICSHELF_BACKUP_KEY")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	switch args[0] {
	case "backup":
		if *output == "" {
			return errors.New("--output required")
		}
		database, err := config.DatabaseFromEnv(os.Getenv)
		if err != nil {
			return err
		}
		connection, err := database.PostgreSQLURL()
		if err != nil {
			return err
		}
		return takeBackup(ctx, connection, key, *bin, *output)
	case "verify":
		if *input == "" {
			return errors.New("--input required")
		}
		f, err := os.Open(*input)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = openBackup(io.Discard, f, key); err != nil {
			return err
		}
		fmt.Println("Backup integrity and key verified; this does not replace a restore rehearsal.")
		return nil
	case "restore":
		if *input == "" || !*confirmed {
			return errors.New("--input and --confirm-empty required; use COMICSHELF_RESTORE_DATABASE_URL for the empty target")
		}
		return restoreBackup(ctx, os.Getenv("COMICSHELF_RESTORE_DATABASE_URL"), key, *bin, *input)
	default:
		return errors.New("unknown operation")
	}
}
func main() {
	if err := runOps(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
