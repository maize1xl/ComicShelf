package config

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Database contains credentials; never log this value or its connection string.
type Database struct {
	Type      string
	Host      string
	Port      string
	Name      string
	Username  string
	Password  string
	LegacyURL string
}

func DatabaseFromEnv(getenv func(string) string) (Database, error) {
	kind := strings.ToLower(strings.TrimSpace(getenv("DB_TYPE")))
	supplied := kind != ""
	for _, prefix := range []string{"DB_POSTGRESQL_", "DB_MYSQL_"} {
		for _, field := range []string{"HOST", "PORT", "DATABASE", "USERNAME", "PASSWORD"} {
			supplied = supplied || getenv(prefix+field) != ""
		}
	}
	if !supplied && getenv("COMICSHELF_DATABASE_URL") != "" {
		return Database{Type: "postgresql", LegacyURL: getenv("COMICSHELF_DATABASE_URL")}, nil
	}
	if kind == "" {
		kind = "postgresql"
	}
	if kind == "mysql" {
		return Database{}, errors.New("本版本尚不支持 MySQL，请使用 DB_TYPE=postgresql；MySQL 将在独立兼容版本提供")
	}
	if kind != "postgresql" {
		return Database{}, errors.New("DB_TYPE 无效，本版本支持 postgresql")
	}
	prefix, port := "DB_POSTGRESQL_", "5432"
	value := func(field, fallback string) string {
		if v := getenv(prefix + field); v != "" {
			return v
		}
		return fallback
	}
	d := Database{Type: kind, Host: value("HOST", "localhost"), Port: value("PORT", port), Name: value("DATABASE", "comicshelf"), Username: value("USERNAME", "comicshelf"), Password: getenv(prefix + "PASSWORD")}
	n, err := strconv.Atoi(d.Port)
	if err != nil || n < 1 || n > 65535 {
		return Database{}, errors.New(prefix + "PORT 必须为 1–65535")
	}
	if strings.ContainsAny(d.Host, "/?#@ \t\r\n") {
		return Database{}, errors.New(prefix + "HOST 格式无效，只填写主机名或 IP")
	}
	if d.Password == "" {
		return Database{}, errors.New("需要配置 " + prefix + "PASSWORD")
	}
	return d, nil
}

func (d Database) PostgreSQLURL() (string, error) {
	if d.Type != "postgresql" {
		return "", errors.New("当前连接要求 PostgreSQL")
	}
	if d.LegacyURL != "" {
		return d.LegacyURL, nil
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(d.Username, d.Password), Host: net.JoinHostPort(strings.Trim(d.Host, "[]"), d.Port), Path: "/" + d.Name}
	// Preserve database names containing slashes as a single URL path component.
	u.RawPath = "/" + url.PathEscape(d.Name)
	return u.String(), nil
}
