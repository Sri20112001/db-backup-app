package config

import (
	"encoding/hex"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/rs/zerolog/log"
)

type Config struct {
	DatabaseURL      string
	JWTSecret        string
	JWTRefreshSecret string
	Port             string
	GRPCPort         string
	EncryptionKey    string
	// EncryptionKeyBytes is the resolved 32-byte AES-256 key. See
	// resolveEncryptionKey: 64-hex input is decoded; anything else falls
	// back to the legacy first-32-bytes derivation (with a warning) so
	// credentials encrypted by older releases keep decrypting.
	EncryptionKeyBytes []byte
	CORSOrigin         string
	// SMTP is optional: empty SMTPHost disables outgoing alert email.
	SMTPHost     string
	SMTPPort     int
	SMTPUser     string
	SMTPPassword string
	SMTPFrom     string
	// Token lifetimes. Existing sessions keep their issued expiry; new
	// logins pick these up. E.g. 30-day refresh: REFRESH_TOKEN_TTL_DAYS=30.
	AccessTokenTTLMinutes int
	RefreshTokenTTLDays   int
	// TLS is opt-in: set both to serve HTTPS. Empty = plain HTTP (fine on
	// loopback/LAN behind a reverse proxy, not for agents over the internet).
	TLSCertFile string
	TLSKeyFile  string
	// AlertRetentionDays is how long resolved/acknowledged alerts are kept
	// before the health monitor prunes them (firing alerts are never pruned).
	// 0 disables alert retention entirely.
	AlertRetentionDays int
	// HostedMode is for one server shared by customers who don't know each
	// other. The server then never touches customer files on its own disk or
	// connects to private addresses on a customer's behalf, and invitation
	// links only travel by email. Off for self-hosted and desktop installs.
	HostedMode bool
	// PublicURL is where the dashboard is reached (no trailing slash), used
	// for links in emails.
	PublicURL string
}

func Load() *Config {
	// Dev convenience: pick up `server/.env` for plain `go run` / binaries
	// started without a process manager. Missing file is fine (air, docker,
	// and systemd-style envs don't need it). Real environment variables
	// always take precedence — godotenv never overrides those.
	_ = godotenv.Load()

	jwtSecret := getEnv("JWT_SECRET", "")
	if jwtSecret == "" {
		panic("JWT_SECRET environment variable is required")
	}
	if jwtSecret == "change-me-in-production-32chars!!" {
		panic("JWT_SECRET is set to the default placeholder — set a real secret before deploying")
	}
	jwtRefreshSecret := getEnv("JWT_REFRESH_SECRET", "")
	if jwtRefreshSecret == "" {
		panic("JWT_REFRESH_SECRET environment variable is required")
	}
	if jwtRefreshSecret == "change-me-refresh-32chars-secret" {
		panic("JWT_REFRESH_SECRET is set to the default placeholder — set a real secret before deploying")
	}

	encKey := getEnv("ENCRYPTION_KEY", "")
	if encKey == "" {
		panic("ENCRYPTION_KEY environment variable is required — refusing to start without credential encryption")
	}
	if encKey == "change-me-32-byte-encryption-key" {
		panic("ENCRYPTION_KEY is set to the default placeholder — set a real key before deploying")
	}
	keyBytes := resolveEncryptionKey(encKey)

	databaseURL := getEnv("DATABASE_URL", "host=localhost user=postgres password=postgres dbname=db_backup port=5432 sslmode=disable")
	// DB_SSLMODE overrides the sslmode embedded in DATABASE_URL without
	// forcing operators to rewrite the whole DSN. Remote production
	// databases want `require` at minimum, `verify-full` with a CA.
	if mode := strings.TrimSpace(getEnv("DB_SSLMODE", "")); mode != "" {
		databaseURL = overrideSSLMode(databaseURL, mode)
		log.Info().Str("sslmode", mode).Msg("database TLS mode overridden by DB_SSLMODE")
	}

	hosted := getEnvBool("HOSTED_MODE")
	publicURL := strings.TrimRight(strings.TrimSpace(getEnv("PUBLIC_URL", "")), "/")
	if hosted && !strings.HasPrefix(publicURL, "https://") {
		panic("HOSTED_MODE needs PUBLIC_URL, the https:// address of the dashboard")
	}

	return &Config{
		DatabaseURL:      databaseURL,
		JWTSecret:        jwtSecret,
		JWTRefreshSecret: jwtRefreshSecret,
		Port:             getEnv("PORT", "7541"),
		GRPCPort:         getEnv("GRPC_PORT", "9090"),
		EncryptionKey:    encKey,
		EncryptionKeyBytes: keyBytes,
		CORSOrigin:       getEnv("CORS_ORIGIN", "http://localhost:7540"),
		SMTPHost:         getEnv("SMTP_HOST", ""),
		SMTPPort:         getEnvInt("SMTP_PORT", 587),
		SMTPUser:         getEnv("SMTP_USER", ""),
		SMTPPassword:     getEnv("SMTP_PASSWORD", ""),
		SMTPFrom:         getEnv("SMTP_FROM", ""),
		AccessTokenTTLMinutes: getEnvInt("ACCESS_TOKEN_TTL_MINUTES", 60),
		RefreshTokenTTLDays:   getEnvInt("REFRESH_TOKEN_TTL_DAYS", 7),
		TLSCertFile: getEnv("TLS_CERT_FILE", ""),
		TLSKeyFile:  getEnv("TLS_KEY_FILE", ""),
		AlertRetentionDays: getEnvInt("ALERT_RETENTION_DAYS", 90),
		HostedMode: hosted,
		PublicURL:  publicURL,
	}
}

// resolveEncryptionKey derives the 32-byte AES-256 key from ENCRYPTION_KEY.
//
// Correct format: 64 hex characters (e.g. `openssl rand -hex 32`), decoded
// to 32 bytes. Anything else of length ≥ 32 keeps the pre-v1 legacy
// derivation (first 32 raw bytes) so credentials encrypted by older
// releases keep decrypting — but it logs loudly, because raw ASCII bytes
// carry less entropy than random key material. To migrate: re-create the
// affected storage targets after switching to a 64-hex key.
func resolveEncryptionKey(encKey string) []byte {
	trimmed := strings.TrimSpace(encKey)
	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded
	}
	if len(trimmed) < 32 {
		panic("ENCRYPTION_KEY must be 64 hex characters (or at least 32 characters legacy format)")
	}
	key := make([]byte, 32)
	copy(key, []byte(trimmed))
	log.Warn().Msg("ENCRYPTION_KEY is not 64 hex characters — using legacy first-32-bytes derivation; switch to `openssl rand -hex 32` and re-create storage targets")
	return key
}

// overrideSSLMode swaps (or appends) the sslmode in either DSN flavor:
// key=value pairs (`host=… sslmode=disable`) or postgres:// URLs.
func overrideSSLMode(dsn, mode string) string {
	if u, err := url.Parse(strings.TrimSpace(dsn)); err == nil && u.Scheme != "" {
		q := u.Query()
		q.Set("sslmode", mode)
		u.RawQuery = q.Encode()
		return u.String()
	}
	parts := strings.Fields(dsn)
	found := false
	for i, p := range parts {
		if k, _, ok := strings.Cut(p, "="); ok && k == "sslmode" {
			parts[i] = "sslmode=" + mode
			found = true
		}
	}
	if !found {
		parts = append(parts, "sslmode="+mode)
	}
	return strings.Join(parts, " ")
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// getEnvBool panics on anything but a recognizable boolean: a typo must not
// silently leave a protection off.
func getEnvBool(key string) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		panic(key + " must be true or false")
	}
	return b
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
