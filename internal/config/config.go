// Package config loads application settings from environment variables.
// In development, values can come from a .env file (see .env.example).
package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Env             string // "development", "test" or "production"
	Port            string
	ShutdownTimeout time.Duration

	// URLs
	APIURL      string   // public URL of this API (used for OAuth callbacks)
	FrontendURL string   // public URL of the React app (used in email links)
	CORSOrigins []string // frontend URLs allowed to call the API
	// IPs/CIDRs of reverse proxies allowed to set X-Forwarded-For (empty = none)
	TrustedProxies []string

	// Database
	DatabaseURL    string
	DBMaxOpenConns int
	DBMaxIdleConns int
	MigrateOnStart bool

	// Redis
	RedisURL string

	// Auth
	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	CookieSecure    bool
	CookieSameSite  string // "lax", "strict" or "none"

	// OAuth (a provider is enabled only when its client ID is set)
	GitHubClientID     string
	GitHubClientSecret string
	GoogleClientID     string
	GoogleClientSecret string

	// Email (SMTP: Mailpit locally, Resend/Brevo SMTP in production)
	SMTPHost     string
	SMTPPort     int
	SMTPUser     string
	SMTPPassword string
	SMTPFrom     string

	// File storage (S3-compatible: SeaweedFS locally, Cloudflare R2 in production)
	S3Endpoint       string // used by the API itself
	S3PublicEndpoint string // used in presigned URLs the browser calls
	S3Region         string
	S3Bucket         string
	S3AccessKey      string
	S3SecretKey      string
	MaxUploadBytes   int64

	// Background work
	EmbeddedWorker    bool // run the job worker and scheduler inside the API process
	WorkerConcurrency int

	// Protection
	RateLimitPerMinute     int
	AuthRateLimitPerMinute int

	// Observability
	OTLPEndpoint string // e.g. localhost:4318; empty disables tracing
	PprofAddr    string // e.g. localhost:6060; empty disables pprof
}

func Load() (Config, error) {
	// Ignore the error: in production there is usually no .env file.
	_ = godotenv.Load()

	env := getEnv("APP_ENV", "development")
	cfg := Config{
		Env:             env,
		Port:            getEnv("PORT", "8080"),
		ShutdownTimeout: getEnvDuration("SHUTDOWN_TIMEOUT", 10*time.Second),

		APIURL:         strings.TrimRight(getEnv("API_URL", "http://localhost:8080"), "/"),
		FrontendURL:    strings.TrimRight(getEnv("FRONTEND_URL", "http://localhost:5173"), "/"),
		CORSOrigins:    getEnvList("CORS_ALLOWED_ORIGINS", "http://localhost:5173"),
		TrustedProxies: getEnvList("TRUSTED_PROXIES", ""),

		DatabaseURL:    getEnv("DATABASE_URL", "postgres://teamboard:teamboard@localhost:5432/teamboard?sslmode=disable"),
		DBMaxOpenConns: getEnvInt("DB_MAX_OPEN_CONNS", 25),
		DBMaxIdleConns: getEnvInt("DB_MAX_IDLE_CONNS", 10),
		MigrateOnStart: getEnvBool("MIGRATE_ON_START", true),

		RedisURL: getEnv("REDIS_URL", "redis://localhost:6379/0"),

		JWTSecret:       getEnv("JWT_SECRET", "dev-only-secret-change-me-in-production"),
		AccessTokenTTL:  getEnvDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL: getEnvDuration("REFRESH_TOKEN_TTL", 30*24*time.Hour),
		CookieSecure:    getEnvBool("COOKIE_SECURE", env == "production"),
		CookieSameSite:  strings.ToLower(getEnv("COOKIE_SAMESITE", "lax")),

		GitHubClientID:     getEnv("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret: getEnv("GITHUB_CLIENT_SECRET", ""),
		GoogleClientID:     getEnv("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret: getEnv("GOOGLE_CLIENT_SECRET", ""),

		SMTPHost:     getEnv("SMTP_HOST", "localhost"),
		SMTPPort:     getEnvInt("SMTP_PORT", 1025),
		SMTPUser:     getEnv("SMTP_USER", ""),
		SMTPPassword: getEnv("SMTP_PASSWORD", ""),
		SMTPFrom:     getEnv("SMTP_FROM", "TeamBoard <no-reply@teamboard.local>"),

		S3Endpoint:       getEnv("S3_ENDPOINT", "http://localhost:9000"),
		S3PublicEndpoint: getEnv("S3_PUBLIC_ENDPOINT", "http://localhost:9000"),
		S3Region:         getEnv("S3_REGION", "us-east-1"),
		S3Bucket:         getEnv("S3_BUCKET", "teamboard"),
		S3AccessKey:      getEnv("S3_ACCESS_KEY", "teamboard"),
		S3SecretKey:      getEnv("S3_SECRET_KEY", "teamboard-dev-secret"),
		MaxUploadBytes:   int64(getEnvInt("MAX_UPLOAD_MB", 10)) * 1024 * 1024,

		EmbeddedWorker:    getEnvBool("EMBEDDED_WORKER", true),
		WorkerConcurrency: getEnvInt("WORKER_CONCURRENCY", 4),

		RateLimitPerMinute:     getEnvInt("RATE_LIMIT_PER_MINUTE", 300),
		AuthRateLimitPerMinute: getEnvInt("AUTH_RATE_LIMIT_PER_MINUTE", 20),

		OTLPEndpoint: getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		PprofAddr:    getEnv("PPROF_ADDR", ""),
	}

	if cfg.IsProduction() && strings.HasPrefix(cfg.JWTSecret, "dev-only") {
		return cfg, errors.New("JWT_SECRET must be set in production")
	}
	if len(cfg.JWTSecret) < 32 {
		return cfg, errors.New("JWT_SECRET must be at least 32 characters")
	}
	return cfg, nil
}

func (c Config) IsProduction() bool { return c.Env == "production" }

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if b, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return b
	}
	return fallback
}

// getEnvDuration reads values like "15m", "720h" or "10s".
func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return d
	}
	return fallback
}

// getEnvList reads a comma-separated list, e.g. "http://a.com,http://b.com".
func getEnvList(key, fallback string) []string {
	var out []string
	for _, part := range strings.Split(getEnv(key, fallback), ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
