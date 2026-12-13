package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	minSecretLength = 32
)

var disallowedDefaultSecrets = map[string]bool{
	"dev-change-this-jwt-secret-in-production": true,
	"change-me-in-production":                  true,
	"secret":                                   true,
	"changeme":                                 true,
	"videotv":                                  true,
	"jwt_secret":                               true,
}

type Config struct {
	Port                    string
	DatabaseURL             string
	JWTSecret               string
	StreamTokenSecret       string
	AllowInsecureDevSecrets bool
	AllowedOrigins          []string
	TrustedProxies          []string
	StreamURLTTLMinutes     int
	MaxTranscodeConcurrent  int
	MaxTranscodePerUser     int
	R2AccessKey             string
	R2SecretKey             string
	R2Bucket                string
	R2Endpoint              string
	R2PublicURL             string
	JellyfinActive          bool
	JellyfinURL             string
	JellyfinAPIKey          string
	TMDBAPIKey              string
	TMDBLanguage            string
	OMDBAPIKey              string
	FFprobePath             string
	FFmpegPath              string
	// HLS live sessions + transcoded segment cache
	HLSCacheDir      string
	HLSCacheTTLHours int
	HLSCacheMaxGB    int
	// Background optimization (H.264 + AAC stereo + faststart, subtitles to VTT)
	OptimizeOnUpload    bool
	OptimizeConcurrency int
	OptimizeWorkDir     string
}

func Load() Config {
	jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	streamSecret := strings.TrimSpace(os.Getenv("STREAM_TOKEN_SECRET"))

	trusted := splitCSV(envOr("TRUSTED_PROXIES", "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"))
	origins := splitCSV(os.Getenv("CORS_ALLOWED_ORIGINS"))

	return Config{
		Port:                    envOr("PORT", "8080"),
		DatabaseURL:             envOr("DATABASE_URL", "postgres://postgres:password123@P@localhost:5434/videotv?sslmode=disable"),
		JWTSecret:               jwtSecret,
		StreamTokenSecret:       streamSecret,
		AllowInsecureDevSecrets: envBool("ALLOW_INSECURE_DEV_SECRETS", false),
		AllowedOrigins:          origins,
		TrustedProxies:          trusted,
		StreamURLTTLMinutes:     envInt("STREAM_URL_TTL_MINUTES", 60, 10, 180),
		MaxTranscodeConcurrent:  envInt("MAX_TRANSCODE_CONCURRENT", 2, 1, 16),
		MaxTranscodePerUser:     envInt("MAX_TRANSCODE_PER_USER", 1, 1, 4),
		R2AccessKey:             os.Getenv("CLOUDFLARE_R2_ACCESS_KEY_ID"),
		R2SecretKey:             os.Getenv("CLOUDFLARE_R2_SECRET_ACCESS_KEY"),
		R2Bucket:                envOr("CLOUDFLARE_R2_BUCKET", "videotv-media"),
		R2Endpoint:              os.Getenv("CLOUDFLARE_R2_ENDPOINT"),
		R2PublicURL:             os.Getenv("CLOUDFLARE_R2_PUBLIC_URL"),
		JellyfinActive:          envBool("JELLYFIN_ACTIVE", false),
		JellyfinURL:             envOr("JELLYFIN_SERVER_URL", "http://localhost:8096"),
		JellyfinAPIKey:          os.Getenv("JELLYFIN_API_KEY"),
		TMDBAPIKey:              os.Getenv("TMDB_API_KEY"),
		TMDBLanguage:            envOr("TMDB_LANGUAGE", "es-MX"),
		OMDBAPIKey:              os.Getenv("OMDB_API_KEY"),
		FFprobePath:             envOr("FFPROBE_PATH", "ffprobe"),
		FFmpegPath:              envOr("FFMPEG_PATH", "ffmpeg"),
		HLSCacheDir:             envOr("HLS_CACHE_DIR", os.TempDir()+"/videotv-hls"),
		HLSCacheTTLHours:        envInt("HLS_CACHE_TTL_HOURS", 24, 1, 720),
		HLSCacheMaxGB:           envInt("HLS_CACHE_MAX_GB", 20, 1, 10000),
		OptimizeOnUpload:        envBool("OPTIMIZE_ON_UPLOAD", true),
		OptimizeConcurrency:     envInt("OPTIMIZE_CONCURRENCY", 1, 1, 8),
		OptimizeWorkDir:         envOr("OPTIMIZE_WORK_DIR", os.TempDir()+"/videotv-optimize"),
	}
}

// Validate checks security-critical startup configuration and refuses weak or default secrets.
func (c Config) Validate() error {
	secret := strings.TrimSpace(c.JWTSecret)
	if secret == "" {
		return errors.New("JWT_SECRET is required and cannot be empty (generate at least 32 random bytes, e.g. `openssl rand -hex 32`)")
	}
	if !c.AllowInsecureDevSecrets {
		if disallowedDefaultSecrets[strings.ToLower(secret)] {
			return errors.New("JWT_SECRET cannot use a known default/placeholder value")
		}
		if len(secret) < minSecretLength {
			return fmt.Errorf("JWT_SECRET must be at least %d characters long (got %d)", minSecretLength, len(secret))
		}
	}
	if s := strings.TrimSpace(c.StreamTokenSecret); s != "" && !c.AllowInsecureDevSecrets {
		if disallowedDefaultSecrets[strings.ToLower(s)] {
			return errors.New("STREAM_TOKEN_SECRET cannot use a known default/placeholder value")
		}
		if len(s) < minSecretLength {
			return fmt.Errorf("STREAM_TOKEN_SECRET must be at least %d characters long (got %d)", minSecretLength, len(s))
		}
	}
	return nil
}

// EffectiveStreamSecret returns an isolated key for HMAC stream tokens.
// If STREAM_TOKEN_SECRET is unset (or accidentally identical to JWT_SECRET),
// it derives a domain-separated key via HMAC-SHA256 so JWTs and stream tokens
// never share raw signing material.
func (c Config) EffectiveStreamSecret() string {
	s := strings.TrimSpace(c.StreamTokenSecret)
	if s != "" && s != strings.TrimSpace(c.JWTSecret) {
		return s
	}
	mac := hmac.New(sha256.New, []byte(c.JWTSecret))
	mac.Write([]byte("videotv-stream-token-domain-separation-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func envBool(k string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(k)))
	if v == "" {
		return fallback
	}
	switch v {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	default:
		return fallback
	}
}

func envInt(k string, fallback, minVal, maxVal int) int {
	raw := strings.TrimSpace(os.Getenv(k))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
