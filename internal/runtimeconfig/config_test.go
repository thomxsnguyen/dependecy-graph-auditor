package runtimeconfig

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseSecretAndExplicitURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("p@ss:/?#\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POSTGRES_PASSWORD_FILE", file)
	raw, err := DatabaseURL()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := parsed.User.Password()
	if password != "p@ss:/?#" || parsed.Host != "postgres:5432" {
		t.Fatal("database secret was not encoded correctly")
	}
	t.Setenv("DATABASE_URL", "postgres://explicit/test")
	raw, err = DatabaseURL()
	if err != nil || raw != "postgres://explicit/test" {
		t.Fatal("explicit database URL should win")
	}
}
func TestInvalidDatabaseAndLimits(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("POSTGRES_PASSWORD_FILE", "")
	if _, err := DatabaseURL(); err == nil {
		t.Fatal("missing database accepted")
	}
	t.Setenv("TEST_LIMIT", "0")
	if _, err := PositiveInt("TEST_LIMIT", 5); err == nil {
		t.Fatal("zero limit accepted")
	}
}
