package config

import "os"

type Config struct {
	Port           string
	DatabaseURL    string
	JWTSecret      string
	R2AccessKey    string
	R2SecretKey    string
	R2Bucket       string
	R2Endpoint     string
	JellyfinURL    string
	JellyfinAPIKey string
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
		JellyfinURL:    envOr("JELLYFIN_SERVER_URL", "http://localhost:8096"),
		JellyfinAPIKey: os.Getenv("JELLYFIN_API_KEY"),
	}
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
