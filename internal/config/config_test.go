package config

import (
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) LookupFunc {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"APP_SECRET_KEY": strings.Repeat("x", 32),
		"DB_HOST":        "localhost",
		"DB_USER":        "bookly",
		"DB_NAME":        "bookly",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := LoadFrom(envMap(validEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.App.Env != EnvDevelopment || cfg.App.Port != 8080 {
		t.Errorf("unexpected app defaults: %+v", cfg.App)
	}
	if cfg.Session.Duration != 24*time.Hour {
		t.Errorf("session duration = %v", cfg.Session.Duration)
	}
	if got := cfg.DB.DSN(); !strings.Contains(got, "sslmode=disable") || !strings.HasPrefix(got, "postgres://bookly:@localhost:5432/bookly") {
		t.Errorf("unexpected DSN %q", got)
	}
}

func TestLoadMissingRequired(t *testing.T) {
	_, err := LoadFrom(envMap(map[string]string{}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, key := range []string{"APP_SECRET_KEY", "DB_HOST", "DB_USER", "DB_NAME"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s: %v", key, err)
		}
	}
}

func TestLoadInvalidValues(t *testing.T) {
	env := validEnv()
	env["APP_SECRET_KEY"] = "short"
	env["APP_PORT"] = "abc"
	env["SESSION_DURATION"] = "forever"
	env["APP_ENV"] = "staging"
	env["LOG_LEVEL"] = "loud"

	_, err := LoadFrom(envMap(env))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"APP_SECRET_KEY", "APP_PORT", "SESSION_DURATION", "APP_ENV", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestDSNEscapesPassword(t *testing.T) {
	env := validEnv()
	env["DB_PASSWORD"] = "p@ss/word"
	cfg, err := LoadFrom(envMap(env))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg.DB.DSN(), "p%40ss%2Fword") {
		t.Errorf("password not escaped: %s", cfg.DB.DSN())
	}
}

func TestParseEnvLine(t *testing.T) {
	cases := []struct {
		in        string
		key, val  string
		ok, isErr bool
	}{
		{"# comment", "", "", false, false},
		{"", "", "", false, false},
		{"A=1", "A", "1", true, false},
		{"export B = two ", "B", "two", true, false},
		{`C="quoted value"`, "C", "quoted value", true, false},
		{"D=", "D", "", true, false},
		{"novalue", "", "", false, true},
	}
	for _, c := range cases {
		k, v, ok, err := parseEnvLine(c.in)
		if (err != nil) != c.isErr || ok != c.ok || k != c.key || v != c.val {
			t.Errorf("parseEnvLine(%q) = %q,%q,%v,%v", c.in, k, v, ok, err)
		}
	}
}
