package main

import (
	"context"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"videotv-backend/internal/config"
	"videotv-backend/internal/handlers"
	"videotv-backend/internal/r2"
	"videotv-backend/internal/scanner"
	"videotv-backend/internal/telemetry"
)

func main() {
	cfg := config.Load()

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

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.RealIP)
	r.Use(corsMiddleware)

	r.Get("/up", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	r.Route("/api", func(r chi.Router) {
		r.Get("/info", api.ServerInfo)
		r.Post("/auth/login", api.Login)
		r.Get("/stream/{itemId}/transcode", api.TranscodeStream)

		r.Group(func(r chi.Router) {
			r.Use(api.RequireAuth)

			r.Get("/auth/user", api.Me)
			r.Post("/auth/refresh", api.RefreshToken)
			r.Get("/profiles", api.ListProfiles)
			r.Post("/profiles", api.CreateProfile)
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
				r.Delete("/{id}", api.AdminDeleteUser)
			})
		})
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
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

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, X-Profile-Id")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
