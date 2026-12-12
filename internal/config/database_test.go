package config

import (
	"net/url"
	"strings"
	"testing"
)

func TestDatabaseFromEnv(t *testing.T) {
	lookup := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	t.Run("split values and escaping", func(t *testing.T) {
		password := "p@ss:/?#& space"
		d, err := DatabaseFromEnv(lookup(map[string]string{"DB_TYPE": "postgresql", "DB_POSTGRESQL_HOST": "::1", "DB_POSTGRESQL_DATABASE": "comic/name", "DB_POSTGRESQL_PASSWORD": password}))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := d.PostgreSQLURL()
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := u.User.Password()
		if got != password || u.Host != "[::1]:5432" || u.EscapedPath() != "/comic%2Fname" {
			t.Fatal("URL did not preserve connection values")
		}
	})
	t.Run("legacy compatibility", func(t *testing.T) {
		d, err := DatabaseFromEnv(lookup(map[string]string{"COMICSHELF_DATABASE_URL": "postgres://localhost/comics"}))
		if err != nil || d.LegacyURL == "" {
			t.Fatal("legacy connection not retained")
		}
	})
	t.Run("explicit values override legacy", func(t *testing.T) {
		d, err := DatabaseFromEnv(lookup(map[string]string{"DB_TYPE": "postgresql", "DB_POSTGRESQL_PASSWORD": "test-only", "COMICSHELF_DATABASE_URL": "postgres://old/old"}))
		if err != nil || d.LegacyURL != "" || d.Name != "comicshelf" {
			t.Fatal("explicit configuration not selected")
		}
	})
	for name, env := range map[string]map[string]string{
		"invalid engine":   {"DB_TYPE": "other"},
		"mysql deferred":   {"DB_TYPE": "mysql", "DB_MYSQL_PASSWORD": "test-only"},
		"bad port":         {"DB_POSTGRESQL_PORT": "secret-value", "DB_POSTGRESQL_PASSWORD": "test-only"},
		"missing password": {"DB_TYPE": "postgresql"},
		"URL as host":      {"DB_POSTGRESQL_HOST": "postgres://secret-value@localhost", "DB_POSTGRESQL_PASSWORD": "test-only"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := DatabaseFromEnv(lookup(env))
			if err == nil || strings.Contains(err.Error(), "secret-value") {
				t.Fatal("expected sanitized configuration error")
			}
		})
	}
}
