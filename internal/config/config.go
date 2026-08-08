package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	App         App
	Database    Database
	JWT         JWT
	Idempotency Idempotency
	RateLimit   RateLimit
	Cleanup     Cleanup
	Audit       Audit
}

type App struct {
	Port            string
	Environment     string
	LogLevel        string
	ShutdownTimeout time.Duration
}

type Database struct {
	Host            string
	Port            string
	User            string
	Password        string
	Name            string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	LockTimeout     time.Duration
	QueryTimeout    time.Duration

	IdleInTransactionTimeout time.Duration
}

type JWT struct {
	Secret          string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
}

type Idempotency struct {
	TTL time.Duration
}

type RateLimit struct {
	Enabled           bool
	CreatePerMinute   int
	StandardPerMinute int
	IdleTTL           time.Duration
}

type Cleanup struct {
	Interval time.Duration
	Timeout  time.Duration
}

type Audit struct {
	BufferSize   int
	WriteTimeout time.Duration
	DrainTimeout time.Duration
}

func Load() (*Config, error) {
	env := &environment{}

	cfg := &Config{
		App: App{
			Port:            env.optional("APP_PORT", "8080"),
			Environment:     env.optional("APP_ENV", "development"),
			LogLevel:        env.optional("LOG_LEVEL", "info"),
			ShutdownTimeout: env.optionalDuration("APP_SHUTDOWN_TIMEOUT", 10*time.Second),
		},
		Database: Database{
			Host:            env.required("DB_HOST"),
			Port:            env.optional("DB_PORT", "5432"),
			User:            env.required("DB_USER"),
			Password:        env.required("DB_PASSWORD"),
			Name:            env.required("DB_NAME"),
			SSLMode:         env.optional("DB_SSLMODE", "disable"),
			MaxOpenConns:    env.optionalInt("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    env.optionalInt("DB_MAX_IDLE_CONNS", 5),
			ConnMaxLifetime: env.optionalDuration("DB_CONN_MAX_LIFETIME", 5*time.Minute),
			LockTimeout:     env.optionalDuration("DB_LOCK_TIMEOUT", 3*time.Second),
			QueryTimeout:    env.optionalDuration("DB_QUERY_TIMEOUT", 5*time.Second),

			IdleInTransactionTimeout: env.optionalDuration("DB_IDLE_IN_TRANSACTION_TIMEOUT", 10*time.Second),
		},
		JWT: JWT{
			Secret:          env.required("JWT_SECRET"),
			AccessTokenTTL:  env.optionalDuration("JWT_ACCESS_TOKEN_TTL", 15*time.Minute),
			RefreshTokenTTL: env.optionalDuration("JWT_REFRESH_TOKEN_TTL", 7*24*time.Hour),
		},
		Idempotency: Idempotency{
			TTL: env.optionalDuration("IDEMPOTENCY_TTL", 24*time.Hour),
		},
		RateLimit: RateLimit{
			Enabled:           env.optional("RATE_LIMIT_ENABLED", "true") != "false",
			CreatePerMinute:   env.optionalInt("RATE_LIMIT_CREATE_PER_MINUTE", 30),
			StandardPerMinute: env.optionalInt("RATE_LIMIT_STANDARD_PER_MINUTE", 120),
			IdleTTL:           env.optionalDuration("RATE_LIMIT_IDLE_TTL", 10*time.Minute),
		},
		Cleanup: Cleanup{
			Interval: env.optionalDuration("CLEANUP_INTERVAL", time.Hour),
			Timeout:  env.optionalDuration("CLEANUP_TIMEOUT", 30*time.Second),
		},
		Audit: Audit{
			BufferSize:   env.optionalInt("AUDIT_BUFFER_SIZE", 1000),
			WriteTimeout: env.optionalDuration("AUDIT_WRITE_TIMEOUT", 5*time.Second),
			DrainTimeout: env.optionalDuration("AUDIT_DRAIN_TIMEOUT", 5*time.Second),
		},
	}

	if err := env.problems(); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	if len(c.JWT.Secret) < 32 {
		return fmt.Errorf("JWT_SECRET must be at least 32 characters, got %d", len(c.JWT.Secret))
	}
	if c.RateLimit.CreatePerMinute < 1 || c.RateLimit.StandardPerMinute < 1 {
		return fmt.Errorf("rate limits must be at least 1 request per minute")
	}
	if c.Cleanup.Interval < time.Second {
		return fmt.Errorf("CLEANUP_INTERVAL must be at least 1s, got %s", c.Cleanup.Interval)
	}
	if c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return fmt.Errorf("DB_MAX_IDLE_CONNS (%d) cannot exceed DB_MAX_OPEN_CONNS (%d)",
			c.Database.MaxIdleConns, c.Database.MaxOpenConns)
	}
	return nil
}

func (d Database) DSN() string {
	params := url.Values{}
	params.Set("sslmode", d.SSLMode)
	params.Set("lock_timeout", asMilliseconds(d.LockTimeout))
	params.Set("idle_in_transaction_session_timeout", asMilliseconds(d.IdleInTransactionTimeout))

	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(d.User, d.Password),
		Host:     net.JoinHostPort(d.Host, d.Port),
		Path:     "/" + d.Name,
		RawQuery: params.Encode(),
	}
	return dsn.String()
}

func asMilliseconds(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

func (a App) IsProduction() bool {
	return a.Environment == "production"
}

type environment struct {
	missing []string
	invalid []string
}

func (e *environment) required(key string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		e.missing = append(e.missing, key)
	}
	return value
}

func (e *environment) optional(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func (e *environment) optionalInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		e.invalid = append(e.invalid, fmt.Sprintf("%s=%q is not a number", key, raw))
		return fallback
	}
	return value
}

func (e *environment) optionalDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		e.invalid = append(e.invalid, fmt.Sprintf("%s=%q is not a duration (want 15m, 24h)", key, raw))
		return fallback
	}
	return value
}

func (e *environment) problems() error {
	var problems []string
	if len(e.missing) > 0 {
		problems = append(problems, "missing required: "+strings.Join(e.missing, ", "))
	}
	if len(e.invalid) > 0 {
		problems = append(problems, "invalid: "+strings.Join(e.invalid, "; "))
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("config: %s", strings.Join(problems, " | "))
}
