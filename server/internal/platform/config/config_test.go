package config

import (
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost:5432/db",
		"REDIS_URL":    "redis://localhost:6379/0",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(lookupFrom(validEnv()))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Env != EnvLocal || cfg.HTTPAddr != ":8080" || cfg.DBMaxConns != 20 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.ShutdownTimeout != 30*time.Second || cfg.LogLevel != slog.LevelInfo {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadCollectsAllErrors(t *testing.T) {
	_, err := load(lookupFrom(map[string]string{
		"APP_ENV":          "prod",
		"SHUTDOWN_TIMEOUT": "abc",
		"LOG_FORMAT":       "xml",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"DATABASE_URL", "REDIS_URL", "APP_ENV", "SHUTDOWN_TIMEOUT", "LOG_FORMAT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestCORSOrigins(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		origins string
		wantErr bool
		want    int
	}{
		{"local http ok", "local", "http://localhost:5173, http://localhost:3000", false, 2},
		{"wildcard rejected", "local", "*", true, 0},
		{"path rejected", "local", "http://localhost:5173/app", true, 0},
		{"production requires https", "production", "http://app.example.com", true, 0},
		{"production https ok", "production", "https://app.example.com", false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validEnv()
			m["APP_ENV"] = tt.env
			if tt.env == "production" {
				for k, v := range productionSecrets() {
					m[k] = v
				}
			}
			m["CORS_ALLOWED_ORIGINS"] = tt.origins
			cfg, err := load(lookupFrom(m))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && len(cfg.CORSAllowedOrigins) != tt.want {
				t.Errorf("got %d origins, want %d", len(cfg.CORSAllowedOrigins), tt.want)
			}
		})
	}
}

func productionSecrets() map[string]string {
	return map[string]string{
		"AUTH_JWT_SEED":       base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"AUTH_OTP_SECRET":     base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"SMTP_HOST":           "smtp.example.com",
		"STORAGE_SIGNING_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"APP_BASE_URL":        "https://app.example.com",
	}
}

func TestAuthLocalGeneratesEphemeralSecrets(t *testing.T) {
	cfg, err := load(lookupFrom(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Auth.Ephemeral || len(cfg.Auth.JWTSeed) != 32 || len(cfg.Auth.OTPSecret) < 32 {
		t.Fatalf("expected generated secrets, got %+v", cfg.Auth)
	}
	if cfg.Auth.CookieSecure || cfg.Mail.Driver != "log" || !cfg.Storage.Ephemeral || len(cfg.Storage.SigningKey) != 32 || cfg.Storage.Dir != "var/files" {
		t.Errorf("local defaults wrong: cookieSecure=%v driver=%s", cfg.Auth.CookieSecure, cfg.Mail.Driver)
	}
}

func TestProductionRules(t *testing.T) {
	m := validEnv()
	m["APP_ENV"] = "production"
	_, err := load(lookupFrom(m))
	if err == nil || !strings.Contains(err.Error(), "AUTH_JWT_SEED") || !strings.Contains(err.Error(), "SMTP_HOST") ||
		!strings.Contains(err.Error(), "STORAGE_SIGNING_KEY") {
		t.Fatalf("expected secret and SMTP errors, got %v", err)
	}

	for k, v := range productionSecrets() {
		m[k] = v
	}
	cfg, err := load(lookupFrom(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.Ephemeral || !cfg.Auth.CookieSecure || cfg.Mail.Driver != "smtp" || cfg.Storage.Ephemeral {
		t.Errorf("production defaults wrong: %+v %+v", cfg.Auth, cfg.Mail)
	}

	for key, val := range map[string]string{"MAIL_DRIVER": "log", "AUTH_COOKIE_SECURE": "false", "AUTH_JWT_SEED": "c2hvcnQ="} {
		bad := map[string]string{}
		for k, v := range m {
			bad[k] = v
		}
		bad[key] = val
		if _, err := load(lookupFrom(bad)); err == nil {
			t.Errorf("%s=%s accepted in production", key, val)
		}
	}
}

func TestAppBaseURL(t *testing.T) {
	cfg, err := load(lookupFrom(validEnv()))
	if err != nil || cfg.AppBaseURL != "http://localhost:5173" {
		t.Fatalf("local default: %q %v", cfg.AppBaseURL, err)
	}
	tests := []struct {
		name, env, url string
		wantErr        bool
	}{
		{"trailing slash trimmed", "local", "http://localhost:3000/", false},
		{"path rejected", "local", "http://localhost:3000/app", true},
		{"production requires https", "production", "http://app.example.com", true},
		{"production requires a value", "production", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validEnv()
			m["APP_ENV"] = tt.env
			if tt.env == "production" {
				for k, v := range productionSecrets() {
					m[k] = v
				}
			}
			m["APP_BASE_URL"] = tt.url
			cfg, err := load(lookupFrom(m))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && strings.HasSuffix(cfg.AppBaseURL, "/") {
				t.Errorf("trailing slash kept: %q", cfg.AppBaseURL)
			}
		})
	}
}
