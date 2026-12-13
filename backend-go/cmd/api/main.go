package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/config"
	"videotv-backend/internal/handlers"
	"videotv-backend/internal/r2"
	"videotv-backend/internal/scanner"
	"videotv-backend/internal/telemetry"
)

func main() {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid security configuration: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("pgxpool init failed: %v", err)
	}
	defer pool.Close()

	if err := handlers.EnsureSchema(ctx, pool); err != nil {
		log.Printf("warning: schema auto-migration failed: %v", err)
	}

	telemetryAPIKey := ""
	if cfg.JellyfinActive {
		telemetryAPIKey = cfg.JellyfinAPIKey
	}
	tp := telemetry.NewWorkerPool(cfg.JellyfinURL, telemetryAPIKey, 4, 256)
	tp.Start(ctx, 4)
	defer tp.Close()

	r2Client := r2.NewClient(cfg.R2AccessKey, cfg.R2SecretKey, cfg.R2Bucket, cfg.R2Endpoint)
	tmdbClient := scanner.NewTMDBClient(cfg.TMDBAPIKey, cfg.TMDBLanguage)
	omdbClient := scanner.NewOMDBClient(cfg.OMDBAPIKey)
	metadataProvider := scanner.NewCascadeProvider(
		scanner.NamedProvider{Name: "tmdb", Provider: tmdbClient},
		scanner.NamedProvider{Name: "omdb", Provider: omdbClient},
	)
	mediaAnalyzer := scanner.NewFFmpegAnalyzer(cfg.FFprobePath, cfg.FFmpegPath)
	catalogStore := scanner.NewPGCatalogStore(pool)
	mediaScanner := scanner.NewService(r2Client, catalogStore, metadataProvider, mediaAnalyzer, cfg.R2PublicURL)
	jellyfinSyncer := scanner.NewJellyfinSyncer(cfg.JellyfinURL, cfg.JellyfinAPIKey, catalogStore)

	api := handlers.NewAPI(pool, cfg, r2Client, tp, mediaScanner, jellyfinSyncer)
	api.StartBackground(ctx)
	proxyResolver := auth.NewTrustedProxyResolver(cfg.TrustedProxies)

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(proxyResolver.Middleware)
	r.Use(securityHeadersMiddleware)
	r.Use(newCORSMiddleware(cfg.AllowedOrigins))
	r.Use(maxBodySizeMiddleware(1 << 20)) // 1 MB JSON body limit

	r.Get("/up", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	r.Route("/api", func(r chi.Router) {
		r.Get("/info", api.ServerInfo)
		r.Post("/auth/login", api.Login)
		r.Get("/stream/{itemId}/direct", api.DirectStream)
		r.Get("/stream/{itemId}/transcode", api.TranscodeStream)
		// HLS live transcoding (6 s segments, one ffmpeg per user+video, cached on disk)
		r.Get("/stream/{itemId}/hls/{st}/{variant}/index.m3u8", api.HLSPlaylist)
		r.Get("/stream/{itemId}/hls/{st}/{variant}/{segment}", api.HLSSegment)
		r.Delete("/stream/{itemId}/hls/{st}", api.HLSStop)

		r.Group(func(r chi.Router) {
			r.Use(api.RequireAuth)

			r.Get("/auth/user", api.Me)
			r.Post("/auth/refresh", api.RefreshToken)
			r.Post("/auth/change-password", api.ChangePassword)
			r.Post("/auth/logout-all", api.LogoutAll)
			r.Get("/profiles", api.ListProfiles)
			r.Post("/profiles", api.CreateProfile)
			r.Post("/profiles/{id}/select", api.SelectProfile)
			r.Put("/profiles/{id}", api.UpdateProfile)
			r.Delete("/profiles/{id}", api.DeleteProfile)
			r.Post("/profiles/{id}/verify-pin", api.VerifyPin)
			r.Post("/my-list/toggle", api.ToggleMyList)

			r.Get("/home", api.Home)
			r.Get("/stream/home", api.Home)
			r.Get("/search", api.SearchCatalog)
			r.Get("/catalog", api.SearchCatalog)
			r.Get("/media/{itemId}", api.MediaDetail)
			r.Get("/stream/{itemId}/episodes", api.SeriesEpisodes)
			r.Get("/stream/{itemId}", api.ShowStream)
			r.Post("/progress", api.UpdateProgress)
			r.Delete("/progress/{itemId}", api.DeleteProgress)

			r.Route("/admin/media", func(r chi.Router) {
				r.Use(api.RequireAdmin)
				r.Get("/status", api.AdminMediaStatus)
				r.Get("/lookup", api.AdminLookupMetadata)
				r.Get("/catalog", api.AdminCatalog)
				r.Get("/series", api.AdminListSeries)
				r.Post("/series/merge", api.AdminMergeOrRenameSeries)
				r.Patch("/catalog/{itemId}", api.UpdateCatalogItem)
				r.Delete("/catalog/{itemId}", api.DeleteCatalogItem)
				r.Post("/presigned-upload-url", api.PresignedUploadURL)
				r.Post("/presigned-poster-url", api.PresignedPosterURL)
				r.Post("/scan", api.ScanCatalog)
				r.Post("/index", api.IndexMediaItem)
				r.Post("/sync-jellyfin", api.SyncJellyfin)
			})

			r.Route("/admin/users", func(r chi.Router) {
				r.Use(api.RequireAdmin)
				r.Get("/", api.AdminListUsers)
				r.Post("/", api.AdminCreateUser)
				r.Put("/{id}", api.AdminUpdateUser)
				r.Post("/{id}/unlock", api.AdminUnlockUser)
				r.Delete("/{id}", api.AdminDeleteUser)
				r.Get("/{id}/profiles", api.AdminListUserProfiles)
				r.Delete("/{id}/profiles/{profileId}", api.AdminDeleteUserProfile)
			})
		})
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
		// WriteTimeout is intentionally 0 so long FFmpeg streams are not cut globally;
		// transcode.Streamer enforces a per-chunk 30s write deadline instead.
	}

	go func() {
		log.Printf("VideoTV Go API listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func maxBodySizeMiddleware(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func newCORSMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowedSet := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		clean := strings.TrimRight(strings.ToLower(strings.TrimSpace(o)), "/")
		if clean != "" {
			allowedSet[clean] = true
		}
	}

	isAllowed := func(origin string, r *http.Request) bool {
		clean := strings.TrimRight(strings.ToLower(strings.TrimSpace(origin)), "/")
		if clean == "" {
			return false
		}
		if allowedSet[clean] {
			return true
		}
		// Always permit exact same-origin requests matching the incoming Host header.
		if parsed, err := url.Parse(clean); err == nil && parsed.Host != "" && strings.EqualFold(parsed.Host, r.Host) {
			return true
		}
		return false
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" {
				w.Header().Add("Vary", "Origin")
				if isAllowed(origin, r) {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-Profile-Id")
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
					w.Header().Set("Access-Control-Max-Age", "600")
				}
			}
			if r.Method == http.MethodOptions {
				if origin != "" && !isAllowed(origin, r) {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
