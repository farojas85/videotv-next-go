package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/r2"
)

// resolveItemImages hydrates PrimaryImageURL / BackdropImageURL from R2 PosterKey or PreviewKey
// via Presigned GET when a bucket is private (no CLOUDFLARE_R2_PUBLIC_URL).
func (a *API) resolveItemImages(ctx context.Context, it *MediaItem) {
	if it == nil || a.r2 == nil || !a.r2.IsConfigured() {
		return
	}
	if it.PrimaryImageURL != nil && strings.TrimSpace(*it.PrimaryImageURL) != "" {
		return
	}
	key := metadataString(it.Metadata, "PosterKey")
	if key == "" {
		key = metadataString(it.Metadata, "PreviewKey")
	}
	if key == "" {
		return
	}
	if signed, err := a.r2.PresignGet(ctx, key, 4*time.Hour); err == nil && signed != "" {
		it.PrimaryImageURL = &signed
		if it.BackdropImageURL == nil || strings.TrimSpace(*it.BackdropImageURL) == "" {
			it.BackdropImageURL = &signed
		}
	}
}

// PresignedPosterURL handles POST /api/admin/media/presigned-poster-url
func (a *API) PresignedPosterURL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title          string `json:"title"`
		Year           int    `json:"year"`
		Filename       string `json:"filename"`
		ExpiresMinutes int    `json:"expires_in_minutes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Filename) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El nombre de archivo de portada es requerido."})
		return
	}
	if body.ExpiresMinutes < 5 || body.ExpiresMinutes > 120 {
		body.ExpiresMinutes = 30
	}

	key, contentType, err := r2.BuildPosterKey(body.Title, body.Year, body.Filename)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": err.Error()})
		return
	}

	uploadURL, err := a.r2.PresignPut(r.Context(), key, contentType, time.Duration(body.ExpiresMinutes)*time.Minute)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "No se pudo firmar la subida del póster en R2."})
		return
	}

	posterURL := ""
	if pub := strings.TrimRight(strings.TrimSpace(a.cfg.R2PublicURL), "/"); pub != "" {
		posterURL = pub + "/" + key
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "success",
		"target_path": key,
		"poster_url":  posterURL,
		"method":      "PUT",
		"upload_url":  uploadURL,
		"headers":     map[string]string{"Content-Type": contentType},
	})
}

// MediaDetail handles GET /api/media/{itemId}
// Returns full item metadata, episodes (for Series), my_list status, watch progress, and similar items.
func (a *API) MediaDetail(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "ID inválido."})
		return
	}

	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida."})
		return
	}

	profileID, _, isKids, err := a.resolveProfile(r.Context(), claims.UserID, r)
	if err != nil || profileID == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": "profile_required", "message": "Selecciona un perfil válido."})
		return
	}

	var it MediaItem
	var gRaw, mRaw []byte
	err = a.db.QueryRow(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog WHERE jellyfin_item_id = $1`,
		itemID,
	).Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Contenido no encontrado."})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Error al consultar el contenido."})
		return
	}
	_ = json.Unmarshal(gRaw, &it.Genres)
	_ = json.Unmarshal(mRaw, &it.Metadata)

	if allowed, denyMsg := canProfileAccessMedia(access.Permissions, isKids, it.IsAdult, it.Type, it.Rating); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": denyMsg})
		return
	}

	a.resolveItemImages(r.Context(), &it)
	durSec := metadataInt(it.Metadata, "DurationSeconds")
	resolution := metadataString(it.Metadata, "Resolution")

	episodes := []EpisodeDTO{}
	if it.Type == "Series" {
		if eps, epsErr := a.fetchSeriesEpisodesForItem(r.Context(), it, access.Permissions, isKids); epsErr == nil {
			episodes = eps
			seasons := map[int]struct{}{}
			for _, ep := range eps {
				seasons[ep.Season] = struct{}{}
			}
			it.EpisodesCount = len(eps)
			it.SeasonsCount = len(seasons)
		}
	}

	var inMyList bool
	var posSec int
	var pct float64
	if profileID != "" {
		_ = a.db.QueryRow(r.Context(),
			`SELECT EXISTS(SELECT 1 FROM my_list WHERE profile_id = $1 AND jellyfin_item_id = $2)`,
			profileID, itemID,
		).Scan(&inMyList)
		_ = a.db.QueryRow(r.Context(),
			`SELECT position_seconds, percentage FROM watch_history WHERE profile_id = $1 AND jellyfin_item_id = $2`,
			profileID, itemID,
		).Scan(&posSec, &pct)
	}

	// Find similar titles (same adult flag, overlapping genres or same type, collapsed by series)
	selfGroup := seriesGroupKey(it)
	rows, err := a.db.Query(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog
		 WHERE is_adult = $1 AND jellyfin_item_id <> $2
		 ORDER BY synced_at DESC LIMIT 200`,
		it.IsAdult, itemID,
	)
	similarCandidates := []MediaItem{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var cand MediaItem
			var cgRaw, cmRaw []byte
			if scanErr := rows.Scan(&cand.JellyfinItemID, &cand.Title, &cand.Overview, &cand.Year, &cand.Rating, &cgRaw, &cand.Type, &cand.IsAdult, &cand.PrimaryImageURL, &cand.BackdropImageURL, &cmRaw); scanErr != nil {
				continue
			}
			_ = json.Unmarshal(cgRaw, &cand.Genres)
			_ = json.Unmarshal(cmRaw, &cand.Metadata)
			if seriesGroupKey(cand) == selfGroup {
				continue
			}
			if ok, _ := canProfileAccessMedia(access.Permissions, isKids, cand.IsAdult, cand.Type, cand.Rating); !ok {
				continue
			}
			a.resolveItemImages(r.Context(), &cand)
			similarCandidates = append(similarCandidates, cand)
		}
	}

	collapsedSimilar := collapseSeriesCatalog(similarCandidates)
	// Prioritize items sharing at least one genre, then same type
	genreSet := map[string]bool{}
	for _, g := range it.Genres {
		genreSet[strings.ToLower(g)] = true
	}
	prioritized := []MediaItem{}
	fallback := []MediaItem{}
	for _, c := range collapsedSimilar {
		shared := false
		for _, g := range c.Genres {
			if genreSet[strings.ToLower(g)] {
				shared = true
				break
			}
		}
		if shared {
			prioritized = append(prioritized, c)
		} else if c.Type == it.Type {
			fallback = append(fallback, c)
		}
	}
	similar := append(prioritized, fallback...)
	if len(similar) > 12 {
		similar = similar[:12]
	}

	it.Metadata = nil
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"media":            it,
			"duration_seconds": durSec,
			"resolution":       resolution,
			"episodes":         episodes,
			"in_my_list":       inMyList,
			"progress": map[string]any{
				"position_seconds": posSec,
				"percentage":       pct,
			},
			"similar": similar,
		},
	})
}

// AdminLookupMetadata handles GET /api/admin/media/lookup?type=movie|show&title=...&year=...
// Allows the Admin Upload Studio to auto-fill title, year, duration, rating, genres, synopsis,
// and poster preview from TMDB/OMDb before uploading the file.
func (a *API) AdminLookupMetadata(w http.ResponseWriter, r *http.Request) {
	if a.scanner == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "success",
			"matched": false,
			"message": "Scanner de metadatos no inicializado.",
			"data":    nil,
		})
		return
	}

	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if title == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"status":  "error",
			"message": "El título es obligatorio para buscar metadatos.",
		})
		return
	}

	mediaType := strings.TrimSpace(r.URL.Query().Get("type"))
	if mediaType == "" {
		mediaType = "movie"
	}

	var year int
	if rawYear := strings.TrimSpace(r.URL.Query().Get("year")); rawYear != "" {
		if parsed, err := strconv.Atoi(rawYear); err == nil && parsed >= 1900 && parsed <= 2100 {
			year = parsed
		}
	}

	lookupCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	meta, err := a.scanner.LookupMetadata(lookupCtx, mediaType, title, year)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "success",
			"matched": false,
			"message": err.Error(),
			"data":    nil,
		})
		return
	}
	if meta == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "success",
			"matched": false,
			"message": "No se encontraron coincidencias en TMDB/OMDb para este título.",
			"data":    nil,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "success",
		"matched": true,
		"data":    meta,
	})
}
