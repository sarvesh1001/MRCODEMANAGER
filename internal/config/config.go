package config

import (
	"crypto/sha256"
	"encoding/base64"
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
	Razorpay  RazorpayConfig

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
type RazorpayConfig struct {
	KeyID         string
	KeySecret     string
	WebhookSecret string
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
	ReadHost string // NEW: optional read-replica host (empty = no replica)
	ReadPort int    // NEW: optional read-replica port (<=0 falls back to Port)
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

func (d DBConfig) DSN() string {
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%d/%s?sslmode=%s",
		d.User, d.Password, d.Host, d.Port, d.Name, d.SSLMode,
	)
}

// ReadDSN returns the DSN for the read replica. When no replica is
// configured (ReadHost empty / ReadPort <= 0), it transparently falls
// back to the primary host/port so callers never have to branch.
func (d DBConfig) ReadDSN() string {
	host := d.ReadHost
	if host == "" {
		host = d.Host
	}
	port := d.ReadPort
	if port <= 0 {
		port = d.Port
	}
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%d/%s?sslmode=%s",
		d.User, d.Password, host, port, d.Name, d.SSLMode,
	)
}

// HasReadReplica reports whether a distinct read replica is configured.
func (d DBConfig) HasReadReplica() bool {
	return d.ReadHost != ""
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
	HMACKey   string // base64-encoded, 32 bytes for HMAC-SHA256
	KeyID     string // UUID, identifies master key version
}

type StorageConfig struct {
	Provider  string
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PublicURL string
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
	CredentialsJSON string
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
// Singleton
// ============================================================

var (
	once   sync.Once
	cfg    *Config
	cfgErr error
)

func Load() (*Config, error) {
	once.Do(func() {
		cfg, cfgErr = load()
	})
	return cfg, cfgErr
}

func load() (*Config, error) {
	environment := getEnv("APP_ENV", "development")
	isDev := environment == "development"

	if isDev {
		_ = godotenv.Load()
	}

	logLevel := getEnv("LOG_LEVEL", "info")
	logFormat := getEnv("LOG_FORMAT", ifString(isDev, "console", "json"))

	initLogger(logLevel, logFormat)

	// Load encryption config first — errors here are fatal
	encryptionCfg, err := loadEncryption(isDev)
	if err != nil {
		return nil, fmt.Errorf("encryption config: %w", err)
	}

	cfg := &Config{
		Env:       environment,
		LogLevel:  logLevel,
		LogFormat: logFormat,
		HTTPAddr:  getEnv("HTTP_ADDR", ":8080"),

		Server: ServerConfig{
			ReadTimeout:  getEnvAsDuration("SERVER_READ_TIMEOUT", 15*time.Second),
			WriteTimeout: getEnvAsDuration("SERVER_WRITE_TIMEOUT", 30*time.Second),
			IdleTimeout:  getEnvAsDuration("SERVER_IDLE_TIMEOUT", 60*time.Second),
		},

		DB: DBConfig{
			Host:     getEnv("DB_HOST", "localhost"),
			Port:     getEnvAsInt("DB_PORT", 6432),
			ReadHost: getEnv("DB_READ_HOST", ""),    // NEW
			ReadPort: getEnvAsInt("DB_READ_PORT", 0), // NEW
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

		JWT:        loadJWTConfig(isDev),
		MPIN:       loadMPINConfig(isDev),
		OTP:        loadOTPConfig(isDev),
		Encryption: encryptionCfg,

		Storage: StorageConfig{
			Provider:  getEnv("STORAGE_PROVIDER", "s3"),
			Endpoint:  getEnv("STORAGE_ENDPOINT", ""),
			Region:    getEnv("STORAGE_REGION", "ap-south-1"),
			Bucket:    getEnv("STORAGE_BUCKET", ""),
			AccessKey: getSecureEnv("STORAGE_ACCESS_KEY", ""),
			SecretKey: getSecureEnv("STORAGE_SECRET_KEY", ""),
			PublicURL: getEnv("STORAGE_PUBLIC_URL", ""),
		},
		Razorpay: RazorpayConfig{
			KeyID:         getEnv("RAZORPAY_KEY_ID", ""),
			KeySecret:     getSecureEnv("RAZORPAY_KEY_SECRET", ""),
			WebhookSecret: getSecureEnv("RAZORPAY_WEBHOOK_SECRET", ""),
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
		"db_read_host", cfg.DB.ReadHost, // NEW
		"db_read_port", cfg.DB.ReadPort, // NEW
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
// Sub-loaders
// ============================================================

func loadJWTConfig(isDev bool) JWTConfig {
	return JWTConfig{
		Secret:     getSecureEnv("JWT_SECRET", ifString(isDev, "dev-insecure-jwt-secret-do-not-use-in-prod", "")),
		AccessTTL:  getEnvAsDuration("JWT_ACCESS_TTL", 15*time.Minute),
		RefreshTTL: getEnvAsDuration("JWT_REFRESH_TTL", 168*time.Hour),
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

// loadEncryption — dev uses deterministic fallback keys so data survives restarts.
// Production requires real keys. Hard failure in prod if missing.
func loadEncryption(isDev bool) (EncryptionConfig, error) {
	masterKey := getSecureEnv("ENCRYPTION_MASTER_KEY", "")
	hmacKey := getSecureEnv("ENCRYPTION_HMAC_KEY", "")
	keyID := getEnv("ENCRYPTION_KEY_ID", "00000000-0000-0000-0000-000000000001")

	if isDev {
		if masterKey == "" {
			h := sha256.Sum256([]byte("mr-store-dev-master-key-CHANGE-IN-PROD"))
			masterKey = base64.StdEncoding.EncodeToString(h[:])
			slog.Warn("using DEV default master key — set ENCRYPTION_MASTER_KEY in .env")
		}
		if hmacKey == "" {
			h := sha256.Sum256([]byte("mr-store-dev-hmac-key-CHANGE-IN-PROD"))
			hmacKey = base64.StdEncoding.EncodeToString(h[:])
			slog.Warn("using DEV default HMAC key — set ENCRYPTION_HMAC_KEY in .env")
		}
	} else {
		if masterKey == "" {
			return EncryptionConfig{}, fmt.Errorf("ENCRYPTION_MASTER_KEY is required in production")
		}
		if hmacKey == "" {
			return EncryptionConfig{}, fmt.Errorf("ENCRYPTION_HMAC_KEY is required in production")
		}
	}

	return EncryptionConfig{
		MasterKey: masterKey,
		HMACKey:   hmacKey,
		KeyID:     keyID,
	}, nil
}

// ============================================================
// Logger init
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
// Validation
// ============================================================

func validateConfig(c *Config) {
	if c.IsProduction() {
		if len(c.JWT.Secret) < 32 {
			slog.Warn("JWT_SECRET shorter than 32 chars — weak in production")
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

	if c.DB.Port <= 0 || c.DB.Port > 65535 {
		panic(fmt.Sprintf("DB_PORT out of range: %d", c.DB.Port))
	}
	if c.DB.MaxConns <= 0 {
		panic(fmt.Sprintf("DB_MAX_CONNS must be > 0, got %d", c.DB.MaxConns))
	}
	if c.DB.MinConns > c.DB.MaxConns {
		panic(fmt.Sprintf("DB_MIN_CONNS (%d) > DB_MAX_CONNS (%d)", c.DB.MinConns, c.DB.MaxConns))
	}

	// NEW: read-replica validation. ReadPort only matters when ReadHost is set;
	// when omitted (<=0) it inherits DB_PORT, so only an explicit out-of-range
	// value is a hard error.
	if c.DB.HasReadReplica() {
		if c.DB.ReadPort < 0 || c.DB.ReadPort > 65535 {
			panic(fmt.Sprintf("DB_READ_PORT out of range: %d", c.DB.ReadPort))
		}
		if c.DB.ReadHost == c.DB.Host && c.DB.ReadPort == c.DB.Port {
			slog.Warn("DB_READ_HOST/DB_READ_PORT point at the primary — read pool will mirror write traffic")
		}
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
// Conditional helpers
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