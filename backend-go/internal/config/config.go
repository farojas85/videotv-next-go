package config

import (
	"os"
	"strings"
)

type Config struct {
	Port           string
	DatabaseURL    string
	JWTSecret      string
	R2AccessKey    string
	R2SecretKey    string
	R2Bucket       string
	R2Endpoint     string
	R2PublicURL    string
	JellyfinActive bool
	JellyfinURL    string
	JellyfinAPIKey string
	TMDBAPIKey     string
	TMDBLanguage   string
	OMDBAPIKey     string
	FFprobePath    string
	FFmpegPath     string
}

func Load() Config {
	return Config{
		Port:           envOr("PORT", "8080"),
		DatabaseURL:    envOr("DATABASE_URL", "postgres://postgres:password123@P@localhost:5434/videotv?sslmode=disable"),
		JWTSecret:      envOr("JWT_SECRET", "dev-change-this-jwt-secret-in-production"),
		R2AccessKey:    os.Getenv("CLOUDFLARE_R2_ACCESS_KEY_ID"),
		R2SecretKey:    os.Getenv("CLOUDFLARE_R2_SECRET_ACCESS_KEY"),
		R2Bucket:       envOr("CLOUDFLARE_R2_BUCKET", "videotv-media"),
		R2Endpoint:     os.Getenv("CLOUDFLARE_R2_ENDPOINT"),
		R2PublicURL:    os.Getenv("CLOUDFLARE_R2_PUBLIC_URL"),
		JellyfinActive: envBool("JELLYFIN_ACTIVE", false),
		JellyfinURL:    envOr("JELLYFIN_SERVER_URL", "http://localhost:8096"),
		JellyfinAPIKey: os.Getenv("JELLYFIN_API_KEY"),
		TMDBAPIKey:     os.Getenv("TMDB_API_KEY"),
		TMDBLanguage:   envOr("TMDB_LANGUAGE", "es-MX"),
		OMDBAPIKey:     os.Getenv("OMDB_API_KEY"),
		FFprobePath:    envOr("FFPROBE_PATH", "ffprobe"),
		FFmpegPath:     envOr("FFMPEG_PATH", "ffmpeg"),
	}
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
