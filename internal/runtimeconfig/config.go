// Package runtimeconfig loads deployment settings without putting secrets in logs.
package runtimeconfig

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func DatabaseURL() (string, error) {
	if value := os.Getenv("DATABASE_URL"); value != "" {
		return value, nil
	}
	path := os.Getenv("POSTGRES_PASSWORD_FILE")
	if path == "" {
		return "", errors.New("DATABASE_URL or POSTGRES_PASSWORD_FILE is required")
	}
	password, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read database password file: %w", err)
	}
	if strings.TrimSpace(string(password)) == "" {
		return "", errors.New("database password file is empty")
	}
	host := env("PGHOST", "postgres")
	port := env("PGPORT", "5432")
	connection := url.URL{Scheme: "postgres", Host: host + ":" + port, Path: "/" + env("PGDATABASE", "riskengine"), User: url.UserPassword(env("PGUSER", "riskengine"), strings.TrimSpace(string(password)))}
	query := url.Values{"sslmode": {env("PGSSLMODE", "disable")}, "connect_timeout": {"5"}, "statement_timeout": {env("PGSTATEMENT_TIMEOUT", "15000")}, "lock_timeout": {"5000"}, "pool_max_conns": {"8"}}
	connection.RawQuery = query.Encode()
	return connection.String(), nil
}
func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
func PositiveInt(name string, fallback int) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return n, nil
}
