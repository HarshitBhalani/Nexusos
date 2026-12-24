// Package config loads and validates process configuration from environment
// variables. Invalid configuration fails fast at startup.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Env string

const (
	EnvLocal      Env = "local"
	EnvTest       Env = "test"
	EnvStaging    Env = "staging"
	EnvProduction Env = "production"
)

type Config struct {
	Env                Env
	HTTPAddr           string
	MetricsAddr        string // Prometheus scrape listener; empty disables it
	DatabaseURL        string
	DBMaxConns         int32
	RedisURL           string
	CORSAllowedOrigins []string
	// AppBaseURL is the web app's public origin, used in links sent by email
	// (invitations). APP_BASE_URL; required in staging/production.
	AppBaseURL      string
	TrustedProxies  []netip.Prefix // peers allowed to set X-Forwarded-For
	LogLevel        slog.Level
	LogFormat       string // "json" or "text"
	ShutdownTimeout time.Duration
	RequestTimeout  time.Duration

	Auth    Auth
	Mail    Mail
	Storage Storage
	FCM     FCM

	// TenantDatabaseURL is a login role in nexus_app, used by the worker for
	// tenant jobs (imports, exports) so they run under RLS exactly like the
	// API. Optional; the worker refuses tenant jobs without it.
	TenantDatabaseURL string
}

// Storage configures file storage (doc 02 §7). Only the local driver exists
// so far: files live under Dir and the API serves them through short-lived
// signed URLs, the same contract an S3 driver will offer with presigned URLs.
type Storage struct {
	Driver     string // "local"
	Dir        string
	SigningKey []byte // HMAC key for signed URLs (STORAGE_SIGNING_KEY, base64, >= 32 bytes)
	Ephemeral  bool   // key generated at startup (local/test only)
}

// Auth holds credential secrets. In local/test, missing secrets are generated
// at startup (Ephemeral=true): sessions and pending OTPs then don't survive a
// restart. In staging/production they are required.
type Auth struct {
	JWTSeed  []byte // 32-byte Ed25519 seed (AUTH_JWT_SEED, base64)
	JWTKeyID string
	// JWTPreviousSeed/KeyID: the key being rotated out, still accepted for
	// verification (AUTH_JWT_PREVIOUS_SEED, AUTH_JWT_PREVIOUS_KEY_ID).
	JWTPreviousSeed  []byte
	JWTPreviousKeyID string
	OTPSecret        []byte // >= 32 bytes (AUTH_OTP_SECRET, base64)
	AccessTTL        time.Duration
	CookieSecure     bool
	Ephemeral        bool
}

type Mail struct {
	Driver       string // "log" (local/test only) or "smtp"
	From         string
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
}

// FCM configures Firebase Cloud Messaging HTTP v1 push delivery (optional).
type FCM struct {
	ProjectID string
	// CredentialsFile is a Google service-account JSON key; access tokens are
	// minted from it and refreshed before they expire.
	CredentialsFile string
	// AccessToken is a fixed bearer token, for local testing against a fake
	// endpoint only: real FCM tokens expire after an hour.
	AccessToken string
	Endpoint    string
}

// IsProduction reports whether strict production rules apply.
func (c Config) IsProduction() bool { return c.Env == EnvProduction || c.Env == EnvStaging }

// Load reads configuration from the process environment.
func Load() (Config, error) { return load(os.LookupEnv) }

func load(lookup func(string) (string, bool)) (Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	required := func(key string) string {
		v := get(key, "")
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return v
	}
	duration := func(key, def string) time.Duration {
		raw := get(key, def)
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive duration, got %q", key, raw))
		}
		return d
	}

	cfg := Config{
		Env:             Env(get("APP_ENV", string(EnvLocal))),
		HTTPAddr:        get("HTTP_ADDR", ":8080"),
		MetricsAddr:     get("METRICS_ADDR", ""),
		DatabaseURL:     required("DATABASE_URL"),
		RedisURL:        required("REDIS_URL"),
		LogFormat:       get("LOG_FORMAT", "json"),
		ShutdownTimeout: duration("SHUTDOWN_TIMEOUT", "30s"),
		RequestTimeout:  duration("REQUEST_TIMEOUT", "30s"),
	}

	switch cfg.Env {
	case EnvLocal, EnvTest, EnvStaging, EnvProduction:
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be one of local, test, staging, production, got %q", cfg.Env))
	}

	maxConns, err := strconv.ParseInt(get("DB_MAX_CONNS", "20"), 10, 32)
	if err != nil || maxConns < 1 {
		errs = append(errs, errors.New("DB_MAX_CONNS must be a positive integer"))
	}
	cfg.DBMaxConns = int32(maxConns)

	if err := cfg.LogLevel.UnmarshalText([]byte(get("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if cfg.LogFormat != "json" && cfg.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT must be json or text, got %q", cfg.LogFormat))
	}

	for _, o := range strings.Split(get("CORS_ALLOWED_ORIGINS", ""), ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			errs = append(errs, errors.New("CORS_ALLOWED_ORIGINS must list explicit origins, not *"))
			continue
		}
		u, err := url.Parse(o)
		if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" {
			errs = append(errs, fmt.Errorf("CORS_ALLOWED_ORIGINS: invalid origin %q", o))
			continue
		}
		if cfg.IsProduction() && u.Scheme != "https" {
			errs = append(errs, fmt.Errorf("CORS_ALLOWED_ORIGINS: %q must use https in %s", o, cfg.Env))
			continue
		}
		cfg.CORSAllowedOrigins = append(cfg.CORSAllowedOrigins, o)
	}

	cfg.AppBaseURL = strings.TrimRight(strings.TrimSpace(get("APP_BASE_URL", "")), "/")
	switch {
	case cfg.AppBaseURL == "" && cfg.IsProduction():
		errs = append(errs, fmt.Errorf("APP_BASE_URL is required in %s", cfg.Env))
	case cfg.AppBaseURL == "":
		cfg.AppBaseURL = "http://localhost:5173"
	default:
		u, err := url.Parse(cfg.AppBaseURL)
		switch {
		case err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" || u.RawQuery != "":
			errs = append(errs, fmt.Errorf("APP_BASE_URL: use an origin such as https://app.example.com, got %q", cfg.AppBaseURL))
		case cfg.IsProduction() && u.Scheme != "https":
			errs = append(errs, fmt.Errorf("APP_BASE_URL must use https in %s", cfg.Env))
		}
	}

	for _, p := range strings.Split(get("TRUSTED_PROXIES", ""), ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("TRUSTED_PROXIES: invalid CIDR %q", p))
			continue
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix.Masked())
	}

	cfg.Auth, errs = loadAuth(get, duration, cfg, errs)
	cfg.Mail, errs = loadMail(get, cfg, errs)
	cfg.Storage, errs = loadStorage(get, cfg, errs)
	cfg.FCM = FCM{
		ProjectID:       get("FCM_PROJECT_ID", ""),
		CredentialsFile: get("FCM_CREDENTIALS_FILE", ""),
		AccessToken:     get("FCM_ACCESS_TOKEN", ""),
		Endpoint:        get("FCM_ENDPOINT", ""),
	}
	if cfg.IsProduction() && (cfg.FCM.ProjectID != "" || cfg.FCM.CredentialsFile != "") && cfg.FCM.CredentialsFile == "" {
		errs = append(errs, errors.New("FCM_CREDENTIALS_FILE is required for push in staging and production"))
	}
	cfg.TenantDatabaseURL = get("TENANT_DATABASE_URL", "")

	if cfg.IsProduction() && cfg.LogFormat != "json" {
		errs = append(errs, errors.New("LOG_FORMAT must be json in staging and production"))
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

func loadAuth(get func(string, string) string, duration func(string, string) time.Duration, cfg Config, errs []error) (Auth, []error) {
	a := Auth{
		JWTKeyID:     get("AUTH_JWT_KEY_ID", "k1"),
		AccessTTL:    duration("AUTH_ACCESS_TTL", "15m"),
		CookieSecure: get("AUTH_COOKIE_SECURE", strconv.FormatBool(cfg.Env != EnvLocal && cfg.Env != EnvTest)) == "true",
	}
	decode := func(key string, minLen int) []byte {
		raw := get(key, "")
		if raw == "" {
			return nil
		}
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(b) < minLen {
			errs = append(errs, fmt.Errorf("%s must be base64 of at least %d bytes", key, minLen))
			return nil
		}
		return b
	}
	a.JWTSeed = decode("AUTH_JWT_SEED", 32)
	if a.JWTSeed != nil && len(a.JWTSeed) != 32 {
		errs = append(errs, errors.New("AUTH_JWT_SEED must decode to exactly 32 bytes"))
	}
	a.OTPSecret = decode("AUTH_OTP_SECRET", 32)
	a.JWTPreviousSeed = decode("AUTH_JWT_PREVIOUS_SEED", 32)
	a.JWTPreviousKeyID = get("AUTH_JWT_PREVIOUS_KEY_ID", "")
	if (a.JWTPreviousSeed == nil) != (a.JWTPreviousKeyID == "") {
		errs = append(errs, errors.New("AUTH_JWT_PREVIOUS_SEED and AUTH_JWT_PREVIOUS_KEY_ID must be set together"))
	} else if a.JWTPreviousSeed != nil && (len(a.JWTPreviousSeed) != 32 || a.JWTPreviousKeyID == a.JWTKeyID) {
		errs = append(errs, errors.New("AUTH_JWT_PREVIOUS_SEED must be 32 bytes and AUTH_JWT_PREVIOUS_KEY_ID must differ from AUTH_JWT_KEY_ID"))
	}

	if a.JWTSeed == nil || a.OTPSecret == nil {
		if cfg.IsProduction() {
			errs = append(errs, errors.New("AUTH_JWT_SEED and AUTH_OTP_SECRET are required in staging and production"))
			return a, errs
		}
		a.Ephemeral = true
		if a.JWTSeed == nil {
			a.JWTSeed = randomBytes(32)
		}
		if a.OTPSecret == nil {
			a.OTPSecret = randomBytes(32)
		}
	}
	if cfg.IsProduction() && !a.CookieSecure {
		errs = append(errs, errors.New("AUTH_COOKIE_SECURE must be true in staging and production"))
	}
	if a.AccessTTL > time.Hour {
		errs = append(errs, errors.New("AUTH_ACCESS_TTL must be at most 1h"))
	}
	return a, errs
}

func loadMail(get func(string, string) string, cfg Config, errs []error) (Mail, []error) {
	defDriver := "smtp"
	if cfg.Env == EnvLocal || cfg.Env == EnvTest {
		defDriver = "log"
	}
	m := Mail{
		Driver:       get("MAIL_DRIVER", defDriver),
		From:         get("MAIL_FROM", "NexusOS <no-reply@nexusos.local>"),
		SMTPHost:     get("SMTP_HOST", ""),
		SMTPUsername: get("SMTP_USERNAME", ""),
		SMTPPassword: get("SMTP_PASSWORD", ""),
	}
	port, err := strconv.Atoi(get("SMTP_PORT", "587"))
	if err != nil || port < 1 || port > 65535 {
		errs = append(errs, errors.New("SMTP_PORT must be a valid port"))
	}
	m.SMTPPort = port
	switch m.Driver {
	case "log":
		if cfg.Env != EnvLocal && cfg.Env != EnvTest {
			errs = append(errs, errors.New("MAIL_DRIVER=log is only allowed in local and test (it writes codes to logs)"))
		}
	case "smtp":
		if m.SMTPHost == "" {
			errs = append(errs, errors.New("SMTP_HOST is required when MAIL_DRIVER=smtp"))
		}
	default:
		errs = append(errs, fmt.Errorf("MAIL_DRIVER must be log or smtp, got %q", m.Driver))
	}
	return m, errs
}

func loadStorage(get func(string, string) string, cfg Config, errs []error) (Storage, []error) {
	s := Storage{Driver: get("STORAGE_DRIVER", "local"), Dir: get("STORAGE_DIR", "var/files")}
	if s.Driver != "local" {
		errs = append(errs, fmt.Errorf("STORAGE_DRIVER must be local, got %q", s.Driver))
	}
	if raw := get("STORAGE_SIGNING_KEY", ""); raw != "" {
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(b) < 32 {
			errs = append(errs, errors.New("STORAGE_SIGNING_KEY must be base64 of at least 32 bytes"))
		}
		s.SigningKey = b
	} else if cfg.IsProduction() {
		errs = append(errs, errors.New("STORAGE_SIGNING_KEY is required in staging and production"))
	} else {
		s.SigningKey, s.Ephemeral = randomBytes(32), true
	}
	return s, errs
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
