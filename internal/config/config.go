package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joho/godotenv"
)

// ============================================================
// Root config
// ============================================================

type Config struct {
	Env       string
	LogLevel  string
	LogFormat string
	HTTPAddr  string

	Server       ServerConfig
	DB           DBConfig
	JWT          JWTConfig
	MPIN         MPINConfig
	OTP          OTPConfig
	Encryption   EncryptionConfig
	Storage      StorageConfig
	Email        EmailConfig
	FCM          FCMConfig
	RateLimiting RateLimitingConfig
	Security     SecurityConfig
}

// ============================================================
// Sub-configs
// ============================================================

type ServerConfig struct {
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
}

type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
	SSLMode  string

	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
	ConnectTimeout    time.Duration
	StatementTimeout  time.Duration
}

// DSN builds the Postgres connection string. Used by db.NewClient.
func (d DBConfig) DSN() string {
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%d/%s?sslmode=%s",
		d.User, d.Password, d.Host, d.Port, d.Name, d.SSLMode,
	)
}

type JWTConfig struct {
	Secret     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

type MPINConfig struct {
	MinLength    int
	MaxLength    int
	MaxAttempts  int
	LockDuration time.Duration
}

type OTPConfig struct {
	Length         int
	Expiry         time.Duration
	MaxAttempts    int
	ResendCooldown time.Duration
	SMSProvider    string
	SMSEnabled     bool
	SMSAPIKey      string
	SMSAPISecret   string
	SMSFrom        string
	SMSTemplate    string
}

type EncryptionConfig struct {
	MasterKey string // base64-encoded, 32 bytes for AES-256
}

type StorageConfig struct {
	Provider  string // "s3" or "r2"
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PublicURL string // signed URL base (empty = generate presigned on demand)
}

type EmailConfig struct {
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	FromAddress  string
	Enabled      bool
}

type FCMConfig struct {
	ProjectID       string
	CredentialsJSON string // raw JSON, or path to file
	Enabled         bool
}

type RateLimitingConfig struct {
	OTPPerPhonePerMinute int
	OTPPerPhonePerHour   int
	OTPVerifyPerMinute   int
	MPINVerifyPerMinute  int
	GlobalRPS            int
}

type SecurityConfig struct {
	CORSOrigins []string
}

// ============================================================
// Package state — singleton, load once
// ============================================================

var (
	once   sync.Once
	cfg    *Config
	cfgErr error
)

// Load returns the singleton config. The first call does the actual work;
// subsequent calls return the same instance (or the same error if the first
// call failed). Safe for concurrent use.
func Load() (*Config, error) {
	once.Do(func() {
		cfg, cfgErr = load()
	})
	return cfg, cfgErr
}

func load() (*Config, error) {
	environment := getEnv("APP_ENV", "development")
	isDev := environment == "development"

	// Load .env only in development — prod uses the deployment's env vars.
	if isDev {
		_ = godotenv.Load() // silently no-ops if .env doesn't exist
	}

	logLevel := getEnv("LOG_LEVEL", "info")
	logFormat := getEnv("LOG_FORMAT", ifString(isDev, "console", "json"))

	// Initialize structured logger BEFORE building config so any warning
	// emitted during load() uses the right level and format.
	initLogger(logLevel, logFormat)

	cfg := &Config{
		Env:       environment,
		LogLevel:  logLevel,
		LogFormat: logFormat,
		HTTPAddr:  getEnv("HTTP_ADDR", ":8081"),

		Server: ServerConfig{
			ReadTimeout:  getEnvAsDuration("SERVER_READ_TIMEOUT", 15*time.Second),
			WriteTimeout: getEnvAsDuration("SERVER_WRITE_TIMEOUT", 30*time.Second),
			IdleTimeout:  getEnvAsDuration("SERVER_IDLE_TIMEOUT", 60*time.Second),
		},

		DB: DBConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvAsInt("DB_PORT", 6432),
			User:     mustEnv("DB_USER"),
			Password: getSecureEnv("DB_PASSWORD", ""),
			Name:     mustEnv("DB_NAME"),
			SSLMode:  getEnv("DB_SSLMODE", "disable"),

			MaxConns:          int32(getEnvAsInt("DB_MAX_CONNS", 10)),
			MinConns:          int32(getEnvAsInt("DB_MIN_CONNS", 2)),
			MaxConnLifetime:   getEnvAsDuration("DB_MAX_CONN_LIFETIME", 30*time.Minute),
			MaxConnIdleTime:   getEnvAsDuration("DB_MAX_CONN_IDLE_TIME", 5*time.Minute),
			HealthCheckPeriod: getEnvAsDuration("DB_HEALTH_CHECK_PERIOD", 30*time.Second),
			ConnectTimeout:    getEnvAsDuration("DB_CONNECT_TIMEOUT", 5*time.Second),
			StatementTimeout:  getEnvAsDuration("DB_STATEMENT_TIMEOUT", 5*time.Second),
		},

		JWT:  loadJWTConfig(isDev),
		MPIN: loadMPINConfig(isDev),
		OTP:  loadOTPConfig(isDev),

		Encryption: EncryptionConfig{
			MasterKey: getSecureEnv("ENCRYPTION_MASTER_KEY", ""),
		},

		Storage: StorageConfig{
			Provider:  getEnv("STORAGE_PROVIDER", "s3"),
			Endpoint:  getEnv("STORAGE_ENDPOINT", ""),
			Region:    getEnv("STORAGE_REGION", "ap-south-1"),
			Bucket:    getEnv("STORAGE_BUCKET", ""),
			AccessKey: getSecureEnv("STORAGE_ACCESS_KEY", ""),
			SecretKey: getSecureEnv("STORAGE_SECRET_KEY", ""),
			PublicURL: getEnv("STORAGE_PUBLIC_URL", ""),
		},

		Email: EmailConfig{
			SMTPHost:     getEnv("SMTP_HOST", ""),
			SMTPPort:     getEnvAsInt("SMTP_PORT", 587),
			SMTPUsername: getEnv("SMTP_USERNAME", ""),
			SMTPPassword: getSecureEnv("SMTP_PASSWORD", ""),
			FromAddress:  getEnv("SMTP_FROM_ADDRESS", ""),
			Enabled:      getEnvAsBool("SMTP_ENABLED", false),
		},

		FCM: FCMConfig{
			ProjectID:       getEnv("FCM_PROJECT_ID", ""),
			CredentialsJSON: getEnv("FCM_CREDENTIALS_JSON", ""),
			Enabled:         getEnvAsBool("FCM_ENABLED", false),
		},

		RateLimiting: RateLimitingConfig{
			OTPPerPhonePerMinute: getEnvAsInt("RATE_LIMIT_OTP_PER_PHONE_MIN", ifInt(isDev, 5, 2)),
			OTPPerPhonePerHour:   getEnvAsInt("RATE_LIMIT_OTP_PER_PHONE_HOUR", ifInt(isDev, 50, 10)),
			OTPVerifyPerMinute:   getEnvAsInt("RATE_LIMIT_OTP_VERIFY_MIN", ifInt(isDev, 20, 5)),
			MPINVerifyPerMinute:  getEnvAsInt("RATE_LIMIT_MPIN_VERIFY_MIN", ifInt(isDev, 15, 5)),
			GlobalRPS:            getEnvAsInt("RATE_LIMIT_RPS", 1000),
		},

		Security: SecurityConfig{
			CORSOrigins: getEnvAsSlice("CORS_ORIGINS", []string{"*"}, ","),
		},
	}

	validateConfig(cfg)

	slog.Info("configuration loaded",
		"env", cfg.Env,
		"http_addr", cfg.HTTPAddr,
		"db_host", cfg.DB.Host,
		"db_port", cfg.DB.Port,
		"db_pool_max", cfg.DB.MaxConns,
		"jwt_access_ttl", cfg.JWT.AccessTTL,
		"mpin_max_attempts", cfg.MPIN.MaxAttempts,
		"otp_sms_enabled", cfg.OTP.SMSEnabled,
		"email_enabled", cfg.Email.Enabled,
		"fcm_enabled", cfg.FCM.Enabled,
	)

	return cfg, nil
}

// ============================================================
// Sub-loaders with env-specific defaults
// ============================================================

func loadJWTConfig(isDev bool) JWTConfig {
	return JWTConfig{
		Secret:     getSecureEnv("JWT_SECRET", ifString(isDev, "dev-insecure-jwt-secret-do-not-use-in-prod", "")),
		AccessTTL:  getEnvAsDuration("JWT_ACCESS_TTL", 15*time.Minute),
		RefreshTTL: getEnvAsDuration("JWT_REFRESH_TTL", 168*time.Hour), // 7 days
	}
}

func loadMPINConfig(isDev bool) MPINConfig {
	return MPINConfig{
		MinLength:    getEnvAsInt("MPIN_MIN_LENGTH", 4),
		MaxLength:    getEnvAsInt("MPIN_MAX_LENGTH", 8),
		MaxAttempts:  getEnvAsInt("MPIN_MAX_ATTEMPTS", ifInt(isDev, 5, 3)),
		LockDuration: getEnvAsDuration("MPIN_LOCK_DURATION", ifDuration(isDev, 30*time.Second, 15*time.Minute)),
	}
}

func loadOTPConfig(isDev bool) OTPConfig {
	return OTPConfig{
		Length:         getEnvAsInt("OTP_LENGTH", 6),
		Expiry:         getEnvAsDuration("OTP_EXPIRY_DURATION", 5*time.Minute),
		MaxAttempts:    getEnvAsInt("OTP_MAX_ATTEMPTS", 3),
		ResendCooldown: getEnvAsDuration("OTP_RESEND_COOLDOWN", 60*time.Second),
		SMSProvider:    getEnv("SMS_PROVIDER", ifString(isDev, "mock", "msg91")),
		SMSEnabled:     getEnvAsBool("SMS_ENABLED", !isDev),
		SMSAPIKey:      getSecureEnv("SMS_API_KEY", ""),
		SMSAPISecret:   getSecureEnv("SMS_API_SECRET", ""),
		SMSFrom:        getEnv("SMS_FROM_NUMBER", ""),
		SMSTemplate:    getEnv("SMS_TEMPLATE_ID", ""),
	}
}

// ============================================================
// Logger initialization (used by load(), so it's set before any log call)
// ============================================================

func initLogger(level, format string) {
	lvl := slog.LevelInfo
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}

	var handler slog.Handler
	if format == "console" {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	}
	slog.SetDefault(slog.New(handler))
}

// ============================================================
// Validation — production-only warnings + hard failures
// ============================================================

func validateConfig(c *Config) {
	if c.IsProduction() {
		if len(c.JWT.Secret) < 32 {
			slog.Warn("JWT_SECRET shorter than 32 chars — weak in production")
		}
		if c.JWT.Secret == "" || c.JWT.Secret == "dev-insecure-jwt-secret-do-not-use-in-prod" {
			slog.Warn("JWT_SECRET using dev default in production — set a real value")
		}
		if c.Encryption.MasterKey == "" {
			slog.Warn("ENCRYPTION_MASTER_KEY not set — OTP and MPIN storage will fail")
		}
		if c.OTP.SMSEnabled && c.OTP.SMSAPIKey == "" {
			slog.Warn("SMS_ENABLED=true but SMS_API_KEY is empty")
		}
		if c.OTP.SMSEnabled && c.OTP.SMSFrom == "" {
			slog.Warn("SMS_ENABLED=true but SMS_FROM_NUMBER is empty")
		}
		if c.Email.Enabled && c.Email.SMTPHost == "" {
			slog.Warn("SMTP_ENABLED=true but SMTP_HOST is empty")
		}
		if c.FCM.Enabled && c.FCM.ProjectID == "" {
			slog.Warn("FCM_ENABLED=true but FCM_PROJECT_ID is empty")
		}
		if c.DB.Password == "" {
			slog.Warn("DB_PASSWORD is empty in production")
		}
		if strings.Contains(strings.Join(c.Security.CORSOrigins, ","), "*") {
			slog.Warn("CORS_ORIGINS contains '*' in production — restrict to known origins")
		}
	}

	// Hard failures — these break the app either way
	if c.DB.Port <= 0 || c.DB.Port > 65535 {
		panic(fmt.Sprintf("DB_PORT out of range: %d", c.DB.Port))
	}
	if c.DB.MaxConns <= 0 {
		panic(fmt.Sprintf("DB_MAX_CONNS must be > 0, got %d", c.DB.MaxConns))
	}
	if c.DB.MinConns > c.DB.MaxConns {
		panic(fmt.Sprintf("DB_MIN_CONNS (%d) > DB_MAX_CONNS (%d)", c.DB.MinConns, c.DB.MaxConns))
	}
}

// ============================================================
// Public methods
// ============================================================

func (c *Config) IsDevelopment() bool { return c.Env == "development" }
func (c *Config) IsProduction() bool  { return c.Env == "production" }

// ============================================================
// Env helpers
// ============================================================

func getEnv(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		panic("missing required env var: " + key)
	}
	return v
}

// getSecureEnv is the same as getEnv, but emits a warning in production when
// a value is missing or matches a well-known dev default. KMS-backed secrets
// are a v2 feature.
func getSecureEnv(key, defaultValue string) string {
	v := getEnv(key, "")
	if v == "" {
		if os.Getenv("APP_ENV") == "production" && defaultValue == "" {
			slog.Warn("secure env var missing in production", "key", key)
		}
		return defaultValue
	}
	return v
}

func getEnvAsInt(key string, defaultValue int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return defaultValue
}

func getEnvAsBool(key string, defaultValue bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return defaultValue
}

func getEnvAsDuration(key string, defaultValue time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return defaultValue
}

func getEnvAsSlice(key string, defaultValue []string, sep string) []string {
	if v := os.Getenv(key); v != "" {
		return strings.Split(v, sep)
	}
	return defaultValue
}

// ============================================================
// Conditional helpers — keep env-specific defaults readable
// ============================================================

func ifInt(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

func ifString(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func ifDuration(cond bool, a, b time.Duration) time.Duration {
	if cond {
		return a
	}
	return b
}

func ifBool(cond bool, a, b bool) bool {
	if cond {
		return a
	}
	return b
}
