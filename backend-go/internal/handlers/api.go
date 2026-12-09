package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
	"golang.org/x/time/rate"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/config"
	"videotv-backend/internal/r2"
	"videotv-backend/internal/scanner"
	"videotv-backend/internal/telemetry"
	"videotv-backend/internal/transcode"
)

type ctxKey string

const claimsKey ctxKey = "jwt_claims"

var kidsRatings = []string{"G", "TV-Y", "TV-Y7", "TV-G", "PG"}
var pinRegex = regexp.MustCompile(`^\d{4}$`)
var itemIDRegex = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type MediaItem struct {
	JellyfinItemID   string         `json:"jellyfin_item_id"`
	Title            string         `json:"title"`
	Overview         *string        `json:"overview"`
	Year             *int           `json:"year"`
	Rating           *string        `json:"rating"`
	Genres           []string       `json:"genres"`
	Type             string         `json:"type"`
	IsAdult          bool           `json:"is_adult"`
	EpisodesCount    int            `json:"episodes_count,omitempty"`
	SeasonsCount     int            `json:"seasons_count,omitempty"`
	Season           int            `json:"season,omitempty"`
	Episode          int            `json:"episode,omitempty"`
	EpisodeTitle     string         `json:"episode_title,omitempty"`
	PrimaryImageURL  *string        `json:"primary_image_url,omitempty"`
	BackdropImageURL *string        `json:"backdrop_image_url,omitempty"`
	Metadata         map[string]any `json:"metadata,omitempty"`
}

type globalCatalogCache struct {
	featured    []MediaItem
	trending    []MediaItem
	newest      []MediaItem
	recommended []MediaItem
	movies      []MediaItem
	series      []MediaItem
	adult       []MediaItem
	genres      []map[string]any
	expires     time.Time
}

type API struct {
	db           *pgxpool.Pool
	cfg          config.Config
	r2           *r2.Client
	telemetry    *telemetry.WorkerPool
	scanner      *scanner.Service
	jellyfinSync *scanner.JellyfinSyncer
	streamer     *transcode.Streamer
	loginLimiter *auth.KeyLimiter
	pinLimiter   *auth.KeyLimiter

	cacheMu sync.RWMutex
	cache   map[string]globalCatalogCache
}

func NewAPI(db *pgxpool.Pool, cfg config.Config, r2Client *r2.Client, tp *telemetry.WorkerPool, sc *scanner.Service, jfSync *scanner.JellyfinSyncer) *API {
	return &API{
		db:           db,
		cfg:          cfg,
		r2:           r2Client,
		telemetry:    tp,
		scanner:      sc,
		jellyfinSync: jfSync,
		streamer:     transcode.NewStreamer(cfg.FFmpegPath, 2, 2),
		loginLimiter: auth.NewKeyLimiter(rate.Every(6*time.Second), 10),
		pinLimiter:   auth.NewKeyLimiter(rate.Every(12*time.Second), 5),
		cache:        make(map[string]globalCatalogCache),
	}
}

func (a *API) invalidateCatalogCache() {
	a.cacheMu.Lock()
	a.cache = make(map[string]globalCatalogCache)
	a.cacheMu.Unlock()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (a *API) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := auth.ExtractBearer(r)
		if tok == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Unauthenticated."})
			return
		}
		claims, err := auth.ParseToken(a.cfg.JWTSecret, tok)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Invalid token."})
			return
		}
		ctx := context.WithValue(r.Context(), claimsKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(claimsKey).(*auth.Claims)
		if claims == nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden."})
			return
		}
		access, err := a.loadUserAccess(r.Context(), claims.UserID)
		if err != nil || !access.IsAdmin || !access.IsActive() {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) Login(w http.ResponseWriter, r *http.Request) {
	if !a.loginLimiter.Allow(r.RemoteAddr) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"status": "error", "message": "Demasiados intentos de inicio de sesión. Intenta nuevamente en unos segundos."})
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Client   string `json:"client"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario o contraseña incorrectos"})
		return
	}

	username := NormalizeUsername(body.Username)
	if username == "" || body.Password == "" || strings.ContainsAny(username, " \t\r\n@") {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario o contraseña incorrectos"})
		return
	}

	var id, name, dbUsername, passHash, subStatus string
	var email *string
	var isAdmin bool
	var permsRaw []byte
	err := a.db.QueryRow(r.Context(),
		`SELECT id::text, name, username, email, password, subscription_status, is_admin, catalog_permissions
		 FROM users WHERE username = $1`,
		username,
	).Scan(&id, &name, &dbUsername, &email, &passHash, &subStatus, &isAdmin, &permsRaw)

	if err != nil || !auth.VerifyBcrypt(body.Password, passHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario o contraseña incorrectos"})
		return
	}

	if subStatus != "" && subStatus != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, err := auth.SignToken(a.cfg.JWTSecret, id, dbUsername, isAdmin, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo generar la sesión."})
		return
	}

	perms := ParseCatalogPermissions(permsRaw)
	profiles, _ := a.fetchUserProfiles(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"token":      tok,
		"expires_in": int(ttl.Seconds()),
		"user": map[string]any{
			"id":                  id,
			"name":                name,
			"username":            dbUsername,
			"email":               email,
			"subscription_status": subStatus,
			"is_admin":            isAdmin,
			"catalog_permissions": perms,
		},
		"profiles": profiles,
	})
}

func (a *API) Me(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Usuario no encontrado."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}
	profiles, _ := a.fetchUserProfiles(r.Context(), claims.UserID)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"user": map[string]any{
			"id":                  access.ID,
			"name":                access.Name,
			"username":            access.Username,
			"email":               access.Email,
			"subscription_status": access.SubscriptionStatus,
			"is_admin":            access.IsAdmin,
			"catalog_permissions": access.Permissions,
		},
		"profiles": profiles,
	})
}

func (a *API) fetchUserProfiles(ctx context.Context, userID string) ([]map[string]any, error) {
	rows, err := a.db.Query(ctx,
		`SELECT id::text, name, avatar_url, is_kids, (pin IS NOT NULL AND pin <> '') AS has_pin, preferences
		 FROM profiles WHERE user_id = $1 ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var pid, pname string
		var avatar *string
		var isKids, hasPin bool
		var prefsRaw []byte
		if err := rows.Scan(&pid, &pname, &avatar, &isKids, &hasPin, &prefsRaw); err != nil {
			continue
		}
		var prefs any
		_ = json.Unmarshal(prefsRaw, &prefs)
		out = append(out, map[string]any{
			"id":          pid,
			"name":        pname,
			"avatar_url":  avatar,
			"is_kids":     isKids,
			"has_pin":     hasPin,
			"preferences": prefs,
		})
	}
	return out, nil
}

func (a *API) ListProfiles(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	profiles, err := a.fetchUserProfiles(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to load profiles."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "success",
		"can_create_more": len(profiles) < 5,
		"data":            profiles,
	})
}

func (a *API) CreateProfile(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	var body struct {
		Name   string `json:"name"`
		IsKids bool   `json:"is_kids"`
		Pin    string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Name is required."})
		return
	}
	if body.Pin != "" && !pinRegex.MatchString(body.Pin) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "PIN must be 4 digits."})
		return
	}

	var pinHash *string
	if body.Pin != "" {
		h, err := auth.HashBcrypt(body.Pin)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "PIN hash error."})
			return
		}
		pinHash = &h
	}

	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	defer tx.Rollback(r.Context())

	// Lock user row to prevent TOCTOU race on 5-profile limit
	var lockedID string
	if err := tx.QueryRow(r.Context(), `SELECT id::text FROM users WHERE id = $1 FOR UPDATE`, claims.UserID).Scan(&lockedID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "User not found."})
		return
	}

	var count int
	_ = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM profiles WHERE user_id = $1`, claims.UserID).Scan(&count)
	if count >= 5 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Max 5 profiles allowed."})
		return
	}

	var newID string
	avatar := "https://api.dicebear.com/7.x/bottts/svg?seed=" + strings.TrimSpace(body.Name)
	err = tx.QueryRow(r.Context(),
		`INSERT INTO profiles (id, user_id, name, avatar_url, is_kids, pin, preferences, created_at, updated_at)
		 VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, '{"audio_language":"es"}'::jsonb, NOW(), NOW())
		 RETURNING id::text`,
		claims.UserID, strings.TrimSpace(body.Name), avatar, body.IsKids, pinHash,
	).Scan(&newID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Create failed."})
		return
	}
	_ = tx.Commit(r.Context())

	writeJSON(w, http.StatusCreated, map[string]any{
		"status": "success",
		"data": map[string]any{
			"id":      newID,
			"name":    strings.TrimSpace(body.Name),
			"is_kids": body.IsKids,
			"has_pin": pinHash != nil,
		},
	})
}

func (a *API) DeleteProfile(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	profileID := chi.URLParam(r, "id")
	var body struct {
		CurrentPin string `json:"current_pin"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	defer tx.Rollback(r.Context())

	var lockedID string
	_ = tx.QueryRow(r.Context(), `SELECT id::text FROM users WHERE id = $1 FOR UPDATE`, claims.UserID).Scan(&lockedID)

	var count int
	_ = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM profiles WHERE user_id = $1`, claims.UserID).Scan(&count)
	if count <= 1 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Cannot delete the last profile."})
		return
	}

	var pinHash *string
	err = tx.QueryRow(r.Context(), `SELECT pin FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID).Scan(&pinHash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}
	if pinHash != nil && *pinHash != "" && !auth.VerifyBcrypt(body.CurrentPin, *pinHash) {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Current PIN required."})
		return
	}

	_, _ = tx.Exec(r.Context(), `DELETE FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID)
	_ = tx.Commit(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Profile deleted."})
}

func (a *API) VerifyPin(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	profileID := chi.URLParam(r, "id")

	if !a.pinLimiter.Allow(claims.UserID + ":" + profileID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"status": "error", "message": "Too many PIN attempts."})
		return
	}

	var body struct {
		Pin string `json:"pin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Pin == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "PIN required."})
		return
	}

	var pinHash *string
	err := a.db.QueryRow(r.Context(), `SELECT pin FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID).Scan(&pinHash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}
	if pinHash != nil && *pinHash != "" && !auth.VerifyBcrypt(body.Pin, *pinHash) {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Invalid PIN."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "PIN verified."})
}

type resolvedProfile struct {
	ID        string
	Name      string
	AvatarURL *string
	IsKids    bool
	HasPin    bool
}

func (a *API) resolveProfileDetails(ctx context.Context, userID string, r *http.Request) (resolvedProfile, error) {
	var p resolvedProfile
	reqProfile := r.Header.Get("X-Profile-Id")
	if reqProfile == "" {
		reqProfile = r.URL.Query().Get("profile_id")
	}
	if reqProfile != "" {
		err := a.db.QueryRow(ctx,
			`SELECT id::text, name, avatar_url, is_kids, (pin IS NOT NULL AND pin <> '') AS has_pin FROM profiles WHERE id = $1 AND user_id = $2`,
			reqProfile, userID,
		).Scan(&p.ID, &p.Name, &p.AvatarURL, &p.IsKids, &p.HasPin)
		if err == nil {
			return p, nil
		}
	}
	err := a.db.QueryRow(ctx,
		`SELECT id::text, name, avatar_url, is_kids, (pin IS NOT NULL AND pin <> '') AS has_pin FROM profiles WHERE user_id = $1 ORDER BY created_at ASC LIMIT 1`,
		userID,
	).Scan(&p.ID, &p.Name, &p.AvatarURL, &p.IsKids, &p.HasPin)
	return p, err
}

func (a *API) resolveProfile(ctx context.Context, userID string, r *http.Request) (id, name string, isKids bool, err error) {
	p, err := a.resolveProfileDetails(ctx, userID, r)
	return p.ID, p.Name, p.IsKids, err
}

func (a *API) Home(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "User not found."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	prof, err := a.resolveProfileDetails(r.Context(), claims.UserID, r)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "No profile found."})
		return
	}
	profileID, profileName, isKids := prof.ID, prof.Name, prof.IsKids

	canViewAdult := access.Permissions.Adult && !isKids
	effectivePerms := CatalogPermissions{
		Movies: access.Permissions.Movies,
		Series: access.Permissions.Series,
		Adult:  canViewAdult,
	}

	var (
		global           globalCatalogCache
		continueWatching []map[string]any
		myList           []MediaItem
		myListIDs        []string
	)

	// Run 3 independent queries concurrently via errgroup goroutines
	g, ctx := errgroup.WithContext(r.Context())

	g.Go(func() error {
		var ferr error
		global, ferr = a.getGlobalCatalog(ctx, isKids, effectivePerms)
		return ferr
	})

	g.Go(func() error {
		continueWatching, _ = a.fetchContinueWatching(ctx, profileID, isKids, effectivePerms)
		return nil
	})

	g.Go(func() error {
		myList, myListIDs, _ = a.fetchMyList(ctx, profileID, isKids, effectivePerms)
		return nil
	})

	if err := g.Wait(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Catalog query failed."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "success",
		"is_admin": access.IsAdmin,
		"user": map[string]any{
			"id":       access.ID,
			"name":     access.Name,
			"username": access.Username,
			"is_admin": access.IsAdmin,
		},
		"profile": map[string]any{
			"id":         profileID,
			"name":       profileName,
			"avatar_url": prof.AvatarURL,
			"is_kids":    isKids,
			"has_pin":    prof.HasPin,
		},
		"catalog_permissions": effectivePerms,
		"my_list_ids":         myListIDs,
		"data": map[string]any{
			"featured":          global.featured,
			"trending":          global.trending,
			"newest":            global.newest,
			"recommended":       global.recommended,
			"continue_watching": continueWatching,
			"my_list":           myList,
			"movies":            global.movies,
			"series":            global.series,
			"adult":             global.adult,
			"genres":            global.genres,
		},
	})
}

func (a *API) getGlobalCatalog(ctx context.Context, isKids bool, perms CatalogPermissions) (globalCatalogCache, error) {
	key := fmt.Sprintf("k%t_m%t_s%t_a%t", isKids, perms.Movies, perms.Series, perms.Adult)

	a.cacheMu.RLock()
	cached, ok := a.cache[key]
	a.cacheMu.RUnlock()
	if ok && time.Now().Before(cached.expires) {
		return cached, nil
	}

	allowedTypes := []string{}
	if perms.Movies {
		allowedTypes = append(allowedTypes, "Movie")
	}
	if perms.Series {
		allowedTypes = append(allowedTypes, "Series")
	}

	queryStandard := func(extraWhere, orderBy string, fetchLimit, maxResults int) ([]MediaItem, error) {
		if len(allowedTypes) == 0 {
			return []MediaItem{}, nil
		}
		sql := `SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult, metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		        FROM media_catalog
		        WHERE is_adult = FALSE AND type = ANY($1)`
		args := []any{allowedTypes}
		if isKids {
			sql += " AND rating = ANY($2)"
			args = append(args, kidsRatings)
		}
		if extraWhere != "" {
			sql += " AND " + extraWhere
		}
		sql += " ORDER BY " + orderBy + " LIMIT " + itoa(fetchLimit)

		rows, err := a.db.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []MediaItem{}
		for rows.Next() {
			var it MediaItem
			var gRaw, mRaw []byte
			if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err == nil {
				_ = json.Unmarshal(gRaw, &it.Genres)
				_ = json.Unmarshal(mRaw, &it.Metadata)
				a.resolveItemImages(ctx, &it)
				items = append(items, it)
			}
		}
		collapsed := collapseSeriesCatalog(items)
		if maxResults > 0 && len(collapsed) > maxResults {
			collapsed = collapsed[:maxResults]
		}
		return collapsed, nil
	}

	queryAdult := func(fetchLimit, maxResults int) ([]MediaItem, error) {
		if !perms.Adult || isKids {
			return []MediaItem{}, nil
		}
		sql := `SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult, metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		        FROM media_catalog
		        WHERE is_adult = TRUE
		        ORDER BY synced_at DESC LIMIT ` + itoa(fetchLimit)
		rows, err := a.db.Query(ctx, sql)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []MediaItem{}
		for rows.Next() {
			var it MediaItem
			var gRaw, mRaw []byte
			if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err == nil {
				_ = json.Unmarshal(gRaw, &it.Genres)
				_ = json.Unmarshal(mRaw, &it.Metadata)
				a.resolveItemImages(ctx, &it)
				items = append(items, it)
			}
		}
		collapsed := collapseSeriesCatalog(items)
		if maxResults > 0 && len(collapsed) > maxResults {
			collapsed = collapsed[:maxResults]
		}
		return collapsed, nil
	}

	featured, err := queryStandard("", "synced_at DESC", 200, 5)
	if err != nil {
		return globalCatalogCache{}, err
	}

	newest, _ := queryStandard("", "synced_at DESC", 240, 16)
	trending, _ := queryStandard("", "COALESCE((metadata->>'VoteAverage')::float, 0) DESC, year DESC NULLS LAST, synced_at DESC", 240, 16)
	recommended, _ := queryStandard("", "year DESC NULLS LAST, title ASC", 240, 16)

	adultItems, _ := queryAdult(500, 40)
	if len(featured) == 0 && len(adultItems) > 0 {
		limit := len(adultItems)
		if limit > 5 {
			limit = 5
		}
		featured = append([]MediaItem(nil), adultItems[:limit]...)
	}

	movies := []MediaItem{}
	if perms.Movies {
		movies, _ = queryStandard("type = 'Movie'", "year DESC NULLS LAST, synced_at DESC", 150, 40)
	}
	series := []MediaItem{}
	if perms.Series {
		series, _ = queryStandard("type = 'Series'", "year DESC NULLS LAST, synced_at DESC", 1000, 40)
	}

	genresList := []string{"Acción", "Animación", "Comedia", "Drama", "Ciencia Ficción", "Terror", "Aventura", "Suspenso"}
	byGenre := []map[string]any{}
	for _, gname := range genresList {
		items, _ := queryStandard("genres @> '\""+gname+"\"'::jsonb", "year DESC NULLS LAST, synced_at DESC", 200, 12)
		if len(items) > 0 {
			byGenre = append(byGenre, map[string]any{"genre": gname, "items": items})
		}
	}

	res := globalCatalogCache{
		featured:    featured,
		trending:    trending,
		newest:      newest,
		recommended: recommended,
		movies:      movies,
		series:      series,
		adult:       adultItems,
		genres:      byGenre,
		expires:     time.Now().Add(5 * time.Minute),
	}
	a.cacheMu.Lock()
	a.cache[key] = res
	a.cacheMu.Unlock()
	return res, nil
}

func (a *API) fetchContinueWatching(ctx context.Context, profileID string, isKids bool, perms CatalogPermissions) ([]map[string]any, error) {
	sql := `SELECT w.id::text, w.position_seconds, w.position_ticks, w.percentage, m.jellyfin_item_id, m.title, m.overview, m.year, m.rating, m.genres, m.type, m.is_adult, m.metadata->>'PrimaryImageUrl', m.metadata->>'BackdropImageUrl', m.metadata
	        FROM watch_history w JOIN media_catalog m ON m.jellyfin_item_id = w.jellyfin_item_id
	        WHERE w.profile_id = $1 AND w.completed = false AND w.percentage > 0
	        ORDER BY w.last_watched_at DESC LIMIT 24`

	rows, err := a.db.Query(ctx, sql, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var hid string
		var posSec int
		var posTicks int64
		var pct float64
		var it MediaItem
		var gRaw, mRaw []byte
		if err := rows.Scan(&hid, &posSec, &posTicks, &pct, &it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err == nil {
			if ok, _ := canProfileAccessMedia(perms, isKids, it.IsAdult, it.Type, it.Rating); !ok {
				continue
			}
			_ = json.Unmarshal(gRaw, &it.Genres)
			_ = json.Unmarshal(mRaw, &it.Metadata)
			a.resolveItemImages(ctx, &it)
			it.Metadata = nil
			out = append(out, map[string]any{
				"progress_id":      hid,
				"position_seconds": posSec,
				"position_ticks":   posTicks,
				"percentage":       pct,
				"item":             it,
			})
			if len(out) >= 12 {
				break
			}
		}
	}
	return out, nil
}

func (a *API) fetchMyList(ctx context.Context, profileID string, isKids bool, perms CatalogPermissions) ([]MediaItem, []string, error) {
	sql := `SELECT m.jellyfin_item_id, m.title, m.overview, m.year, m.rating, m.genres, m.type, m.is_adult, m.metadata->>'PrimaryImageUrl', m.metadata->>'BackdropImageUrl', m.metadata
	        FROM my_list l JOIN media_catalog m ON m.jellyfin_item_id = l.jellyfin_item_id
	        WHERE l.profile_id = $1
	        ORDER BY l.added_at DESC LIMIT 40`

	rows, err := a.db.Query(ctx, sql, profileID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := []MediaItem{}
	ids := []string{}
	for rows.Next() {
		var it MediaItem
		var gRaw, mRaw []byte
		if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err == nil {
			if ok, _ := canProfileAccessMedia(perms, isKids, it.IsAdult, it.Type, it.Rating); !ok {
				continue
			}
			_ = json.Unmarshal(gRaw, &it.Genres)
			_ = json.Unmarshal(mRaw, &it.Metadata)
			a.resolveItemImages(ctx, &it)
			it.Metadata = nil
			items = append(items, it)
			ids = append(ids, it.JellyfinItemID)
			if len(items) >= 20 {
				break
			}
		}
	}
	return items, ids, nil
}

func (a *API) ShowStream(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}

	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "User not found."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	profileID, _, isKids, _ := a.resolveProfile(r.Context(), claims.UserID, r)

	var it MediaItem
	var gRaw, mRaw []byte
	err = a.db.QueryRow(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult, metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata FROM media_catalog WHERE jellyfin_item_id = $1`,
		itemID,
	).Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Media not found."})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	_ = json.Unmarshal(gRaw, &it.Genres)
	_ = json.Unmarshal(mRaw, &it.Metadata)
	a.resolveItemImages(r.Context(), &it)

	if allowed, denyMsg := canProfileAccessMedia(access.Permissions, isKids, it.IsAdult, it.Type, it.Rating); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": denyMsg})
		return
	}

	var episodes []EpisodeDTO
	var activeEpisode *EpisodeDTO
	var nextEpisode *EpisodeDTO
	playableItemID := itemID
	mediaPath, _ := it.Metadata["Path"].(string)

	if it.Type == "Series" {
		if eps, epsErr := a.fetchSeriesEpisodesForItem(r.Context(), it); epsErr == nil && len(eps) > 0 {
			episodes = eps
			requestedEpID := strings.TrimSpace(r.URL.Query().Get("episode_id"))
			activeIdx := -1
			if requestedEpID != "" {
				for idx := range episodes {
					if episodes[idx].JellyfinItemID == requestedEpID {
						activeIdx = idx
						break
					}
				}
			}
			if activeIdx == -1 {
				for idx := range episodes {
					if episodes[idx].JellyfinItemID == itemID {
						activeIdx = idx
						break
					}
				}
			}
			if activeIdx == -1 {
				activeIdx = 0
			}
			epCopy := episodes[activeIdx]
			activeEpisode = &epCopy
			playableItemID = epCopy.JellyfinItemID
			if epCopy.R2Key != "" {
				mediaPath = epCopy.R2Key
			}
			if activeIdx+1 < len(episodes) {
				nextCopy := episodes[activeIdx+1]
				nextEpisode = &nextCopy
			}
		}
	}

	// Direct Cloudflare R2 Presigned GET URL (4h TTL, never exposes JELLYFIN_API_KEY)
	if mediaPath == "" {
		mediaPath = "movies/" + it.Title + "/" + it.Title + ".mp4"
	}
	r2Key := r2.KeyFromMediaPath(mediaPath)
	directR2URL, err := a.r2.PresignGet(r.Context(), r2Key, 4*time.Hour)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Failed to sign R2 stream URL."})
		return
	}

	var posSec int
	var pct float64
	_ = a.db.QueryRow(r.Context(),
		`SELECT position_seconds, percentage FROM watch_history WHERE profile_id = $1 AND jellyfin_item_id = $2`,
		profileID, playableItemID,
	).Scan(&posSec, &pct)

	fallbackHLS, _ := it.Metadata["DemoHlsUrl"].(string)
	if fallbackHLS == "" && a.cfg.JellyfinActive && a.cfg.JellyfinURL != "" && a.cfg.JellyfinAPIKey != "" {
		fallbackHLS = strings.TrimRight(a.cfg.JellyfinURL, "/") + "/Videos/" + playableItemID + "/master.m3u8?MediaSourceId=" + playableItemID + "&api_key=" + a.cfg.JellyfinAPIKey
	}
	var fallbackHLSVal any = it.Metadata["DemoHlsUrl"]
	if fallbackHLS != "" {
		fallbackHLSVal = fallbackHLS
	}

	// Evaluate codec & container compatibility for Web / TV clients
	activeMeta := it.Metadata
	if playableItemID != itemID {
		var epMetaRaw []byte
		if epErr := a.db.QueryRow(r.Context(), `SELECT metadata FROM media_catalog WHERE jellyfin_item_id = $1`, playableItemID).Scan(&epMetaRaw); epErr == nil {
			var parsedEpMeta map[string]any
			if json.Unmarshal(epMetaRaw, &parsedEpMeta) == nil && parsedEpMeta != nil {
				activeMeta = parsedEpMeta
			}
		}
	}

	clientProfile := parseClientProfileFromRequest(r)
	mediaProfile := extractMediaProfileFromMetadata(activeMeta, r2Key)
	if mediaProfile.DurationSeconds == 0 && activeEpisode != nil && activeEpisode.DurationSeconds > 0 {
		mediaProfile.DurationSeconds = activeEpisode.DurationSeconds
	}
	decision := transcode.DecidePlayback(mediaProfile, clientProfile)
	compatibleStreamURL := a.buildCompatibleStreamURL(playableItemID, r2Key, decision)

	streamPayload := map[string]any{
		"recommended_mode":      decision.Mode,
		"can_direct_play":       decision.CanDirectPlay,
		"reason":                decision.Reason,
		"direct_stream_url":     directR2URL,
		"compatible_stream_url": compatibleStreamURL,
		"fallback_hls_url":      fallbackHLSVal,
		"r2_key":                r2Key,
		"media_info":            mediaProfile,
		"client_profile":        clientProfile,
	}
	if audioTracks, ok := activeMeta["AudioTracks"]; ok {
		streamPayload["audio_tracks"] = audioTracks
	}
	if subTracks, ok := activeMeta["SubtitleTracks"]; ok {
		streamPayload["subtitle_tracks"] = subTracks
	}
	if extSubs := a.resolveExternalSubtitles(r.Context(), activeMeta); len(extSubs) > 0 {
		streamPayload["external_subtitles"] = extSubs
	}
	if previewKey, ok := it.Metadata["PreviewKey"].(string); ok && strings.TrimSpace(previewKey) != "" {
		if previewURL, perr := a.r2.PresignGet(r.Context(), previewKey, 4*time.Hour); perr == nil && previewURL != "" {
			streamPayload["preview_url"] = previewURL
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"media":            it,
			"playable_item_id": playableItemID,
			"active_episode":   activeEpisode,
			"episodes":         episodes,
			"next_episode":     nextEpisode,
			"stream":           streamPayload,
			"progress": map[string]any{
				"position_seconds": posSec,
				"percentage":       pct,
			},
		},
	})
}

func (a *API) UpdateProgress(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	var body struct {
		ProfileID       string  `json:"profile_id"`
		JellyfinItemID  string  `json:"jellyfin_item_id"`
		PositionSeconds int     `json:"position_seconds"`
		Percentage      float64 `json:"percentage"`
		Completed       *bool   `json:"completed"`
		IsPaused        bool    `json:"is_paused"`
		PlaySessionID   string  `json:"play_session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ProfileID == "" || body.JellyfinItemID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Invalid progress payload."})
		return
	}

	var owned bool
	_ = a.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM profiles WHERE id = $1 AND user_id = $2)`, body.ProfileID, claims.UserID).Scan(&owned)
	if !owned {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Profile does not belong to user."})
		return
	}

	completed := body.Percentage >= 90.0
	if body.Completed != nil {
		completed = *body.Completed
	}
	ticks := int64(body.PositionSeconds) * 10000000

	_, err := a.db.Exec(r.Context(),
		`INSERT INTO watch_history (id, profile_id, jellyfin_item_id, position_seconds, position_ticks, percentage, completed, last_watched_at, created_at, updated_at)
		 VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6, NOW(), NOW(), NOW())
		 ON CONFLICT (profile_id, jellyfin_item_id) DO UPDATE SET
		   position_seconds = EXCLUDED.position_seconds,
		   position_ticks = EXCLUDED.position_ticks,
		   percentage = EXCLUDED.percentage,
		   completed = EXCLUDED.completed,
		   last_watched_at = NOW(),
		   updated_at = NOW()`,
		body.ProfileID, body.JellyfinItemID, body.PositionSeconds, ticks, body.Percentage, completed,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to save progress."})
		return
	}

	// Non-blocking goroutine worker pool report to Jellyfin (only when Jellyfin is enabled)
	if a.cfg.JellyfinActive && a.cfg.JellyfinAPIKey != "" && a.telemetry != nil {
		a.telemetry.Enqueue(telemetry.ProgressEvent{
			ItemID:        body.JellyfinItemID,
			PositionTicks: ticks,
			Completed:     completed,
			IsPaused:      body.IsPaused,
			PlaySessionID: body.PlaySessionID,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "success",
		"message": "Progress updated.",
	})
}

func (a *API) ToggleMyList(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil || !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta no está activa."})
		return
	}
	var body struct {
		ProfileID      string `json:"profile_id"`
		JellyfinItemID string `json:"jellyfin_item_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ProfileID == "" || body.JellyfinItemID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Invalid payload."})
		return
	}

	var isKids bool
	err = a.db.QueryRow(r.Context(), `SELECT is_kids FROM profiles WHERE id = $1 AND user_id = $2`, body.ProfileID, claims.UserID).Scan(&isKids)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden profile."})
		return
	}

	var mediaType string
	var isAdult bool
	var rating *string
	err = a.db.QueryRow(r.Context(), `SELECT type, is_adult, rating FROM media_catalog WHERE jellyfin_item_id = $1`, body.JellyfinItemID).Scan(&mediaType, &isAdult, &rating)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Media not found."})
		return
	}
	if allowed, denyMsg := canProfileAccessMedia(access.Permissions, isKids, isAdult, mediaType, rating); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": denyMsg})
		return
	}

	tag, _ := a.db.Exec(r.Context(), `DELETE FROM my_list WHERE profile_id = $1 AND jellyfin_item_id = $2`, body.ProfileID, body.JellyfinItemID)
	if tag.RowsAffected() > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"status": "success", "in_my_list": false})
		return
	}

	_, err = a.db.Exec(r.Context(),
		`INSERT INTO my_list (id, profile_id, jellyfin_item_id, added_at, created_at, updated_at)
		 VALUES (gen_random_uuid(), $1, $2, NOW(), NOW(), NOW())`,
		body.ProfileID, body.JellyfinItemID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Toggle failed."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "in_my_list": true})
}

func (a *API) PresignedUploadURL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type             string `json:"type"`
		Title            string `json:"title"`
		Year             int    `json:"year"`
		Filename         string `json:"filename"`
		Season           int    `json:"season"`
		Episode          int    `json:"episode"`
		EpisodeTitle     string `json:"episode_title"`
		SubtitleLanguage string `json:"subtitle_language"`
		ExpiresMinutes   int    `json:"expires_in_minutes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Title == "" || body.Filename == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Missing fields."})
		return
	}
	if body.ExpiresMinutes < 5 || body.ExpiresMinutes > 360 {
		body.ExpiresMinutes = 30
	}

	key, contentType, err := r2.BuildMediaKey(body.Type, body.Title, body.Year, body.Season, body.Episode, body.EpisodeTitle, body.Filename, body.SubtitleLanguage)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": err.Error()})
		return
	}

	url, err := a.r2.PresignPut(r.Context(), key, contentType, time.Duration(body.ExpiresMinutes)*time.Minute)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "R2 presign failed."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "success",
		"target_path": key,
		"method":      "PUT",
		"upload_url":  url,
		"headers":     map[string]string{"Content-Type": contentType},
	})
}

func (a *API) AdminCatalog(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult, metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata FROM media_catalog ORDER BY synced_at DESC LIMIT 500`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	defer rows.Close()

	items := []MediaItem{}
	var moviesCount, seriesCount, adultCount int
	for rows.Next() {
		var it MediaItem
		var gRaw, mRaw []byte
		if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err == nil {
			_ = json.Unmarshal(gRaw, &it.Genres)
			_ = json.Unmarshal(mRaw, &it.Metadata)
			a.resolveItemImages(r.Context(), &it)
			if it.Type == "Series" {
				info := extractEpisodeInfo(it)
				it.Season = info.Season
				it.Episode = info.Episode
				it.EpisodeTitle = info.EpisodeTitle
			}
			it.Metadata = nil
			items = append(items, it)
			if it.IsAdult {
				adultCount++
			} else if it.Type == "Series" {
				seriesCount++
			} else {
				moviesCount++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"counts": map[string]int{
			"movies": moviesCount,
			"series": seriesCount,
			"adult":  adultCount,
			"total":  len(items),
		},
		"data": items,
	})
}

func (a *API) UpdateCatalogItem(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	var body struct {
		Title        *string   `json:"title"`
		Overview     *string   `json:"overview"`
		Year         *int      `json:"year"`
		Rating       *string   `json:"rating"`
		Genres       *[]string `json:"genres"`
		IsAdult      *bool     `json:"is_adult"`
		PosterURL    *string   `json:"poster_url"`
		PosterKey    *string   `json:"poster_key"`
		Season       *int      `json:"season"`
		Episode      *int      `json:"episode"`
		EpisodeTitle *string   `json:"episode_title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "JSON inválido."})
		return
	}

	var curTitle string
	var curOverview, curRating *string
	var curYear *int
	var curGenresRaw, curMetaRaw []byte
	var curIsAdult bool
	err := a.db.QueryRow(r.Context(),
		`SELECT title, overview, year, rating, genres, is_adult, metadata FROM media_catalog WHERE jellyfin_item_id = $1`,
		itemID,
	).Scan(&curTitle, &curOverview, &curYear, &curRating, &curGenresRaw, &curIsAdult, &curMetaRaw)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Ítem no encontrado."})
		return
	}

	if body.Title != nil && strings.TrimSpace(*body.Title) != "" {
		curTitle = strings.TrimSpace(*body.Title)
	}
	if body.Overview != nil {
		v := strings.TrimSpace(*body.Overview)
		curOverview = &v
	}
	if body.Year != nil && *body.Year > 0 {
		y := *body.Year
		curYear = &y
	}
	if body.Rating != nil {
		v := strings.TrimSpace(*body.Rating)
		if v == "" {
			curRating = nil
		} else {
			curRating = &v
		}
	}
	if body.Genres != nil {
		b, _ := json.Marshal(*body.Genres)
		curGenresRaw = b
	}
	if body.IsAdult != nil {
		curIsAdult = *body.IsAdult
	}

	meta := map[string]any{}
	_ = json.Unmarshal(curMetaRaw, &meta)
	if body.PosterKey != nil && strings.TrimSpace(*body.PosterKey) != "" {
		pk := strings.TrimPrefix(strings.TrimSpace(*body.PosterKey), "/")
		meta["PosterKey"] = pk
		if pub := strings.TrimRight(strings.TrimSpace(a.cfg.R2PublicURL), "/"); pub != "" {
			meta["PrimaryImageUrl"] = pub + "/" + pk
			meta["BackdropImageUrl"] = pub + "/" + pk
		}
	}
	if body.PosterURL != nil && strings.TrimSpace(*body.PosterURL) != "" {
		pu := strings.TrimSpace(*body.PosterURL)
		meta["PrimaryImageUrl"] = pu
		meta["BackdropImageUrl"] = pu
	}
	if body.Season != nil && *body.Season > 0 {
		meta["Season"] = *body.Season
	}
	if body.Episode != nil && *body.Episode > 0 {
		meta["Episode"] = *body.Episode
	}
	if body.EpisodeTitle != nil {
		et := strings.TrimSpace(*body.EpisodeTitle)
		if et == "" {
			delete(meta, "EpisodeTitle")
		} else {
			meta["EpisodeTitle"] = et
		}
	}
	updatedMetaRaw, _ := json.Marshal(meta)

	_, err = a.db.Exec(r.Context(),
		`UPDATE media_catalog
		 SET title = $1, overview = $2, year = $3, rating = $4, genres = $5::jsonb, is_adult = $6, metadata = $7::jsonb, updated_at = NOW()
		 WHERE jellyfin_item_id = $8`,
		curTitle, curOverview, curYear, curRating, string(curGenresRaw), curIsAdult, string(updatedMetaRaw), itemID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo actualizar el ítem."})
		return
	}

	a.invalidateCatalogCache()
	msg := "\"" + curTitle + "\" actualizado correctamente."
	if body.IsAdult != nil && body.Title == nil && body.Overview == nil && body.Genres == nil {
		if curIsAdult {
			msg = "\"" + curTitle + "\" movido al catálogo Adultos (+18)."
		} else {
			msg = "\"" + curTitle + "\" movido al catálogo estándar."
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "success",
		"message":  msg,
		"is_adult": curIsAdult,
	})
}

func (a *API) DeleteCatalogItem(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	tag, err := a.db.Exec(r.Context(), `DELETE FROM media_catalog WHERE jellyfin_item_id = $1`, itemID)
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Item not found."})
		return
	}
	a.invalidateCatalogCache()
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Item deleted."})
}

func (a *API) ScanCatalog(w http.ResponseWriter, r *http.Request) {
	if a.scanner == nil || !a.scanner.IsStorageConfigured() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Cloudflare R2 is not configured."})
		return
	}

	var body struct {
		Prefix string `json:"prefix"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid JSON body."})
		return
	}

	summary, err := a.scanner.ScanBucket(r.Context(), strings.TrimSpace(body.Prefix))
	if err != nil {
		if errors.Is(err, scanner.ErrStorageNotConfigured) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Cloudflare R2 is not configured."})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": err.Error()})
		return
	}

	a.invalidateCatalogCache()
	writeJSON(w, http.StatusOK, summary)
}

func (a *API) IndexMediaItem(w http.ResponseWriter, r *http.Request) {
	if a.scanner == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "Media scanner not initialized."})
		return
	}

	var body struct {
		Key             string   `json:"key"`
		Type            string   `json:"type"`
		IsAdult         *bool    `json:"is_adult"`
		Title           string   `json:"title"`
		Year            int      `json:"year"`
		Rating          string   `json:"rating"`
		DurationSeconds int      `json:"duration_seconds"`
		PosterURL       string   `json:"poster_url"`
		PosterKey       string   `json:"poster_key"`
		Overview        string   `json:"overview"`
		Genres          []string `json:"genres"`
		Season          int      `json:"season"`
		Episode         int      `json:"episode"`
		EpisodeTitle    string   `json:"episode_title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Key) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Media key is required."})
		return
	}

	res, err := a.scanner.IndexKey(r.Context(), body.Key, &scanner.IndexHints{
		Type:            body.Type,
		IsAdult:         body.IsAdult,
		Title:           body.Title,
		Year:            body.Year,
		Rating:          body.Rating,
		DurationSeconds: body.DurationSeconds,
		PosterURL:       body.PosterURL,
		PosterKey:       body.PosterKey,
		Overview:        body.Overview,
		Genres:          body.Genres,
		Season:          body.Season,
		Episode:         body.Episode,
		EpisodeTitle:    body.EpisodeTitle,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"status":  "error",
			"message": err.Error(),
			"result":  res,
		})
		return
	}

	a.invalidateCatalogCache()
	writeJSON(w, http.StatusOK, res)
}

func (a *API) AdminMediaStatus(w http.ResponseWriter, r *http.Request) {
	r2Configured := a.r2 != nil && a.r2.IsConfigured()
	jellyfinConfigured := strings.TrimSpace(a.cfg.JellyfinURL) != "" && strings.TrimSpace(a.cfg.JellyfinAPIKey) != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"jellyfin_active":     a.cfg.JellyfinActive,
		"jellyfin_configured": jellyfinConfigured,
		"r2_configured":       r2Configured,
		"tmdb_configured":     strings.TrimSpace(a.cfg.TMDBAPIKey) != "",
		"omdb_configured":     strings.TrimSpace(a.cfg.OMDBAPIKey) != "",
	})
}

func (a *API) SyncJellyfin(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.JellyfinActive {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"status":  "error",
			"message": "Jellyfin está desactivado (configura JELLYFIN_ACTIVE=true)",
		})
		return
	}
	if a.jellyfinSync == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status":  "error",
			"message": "Jellyfin syncer not initialized.",
		})
		return
	}

	summary, err := a.jellyfinSync.Sync(r.Context())
	if err != nil {
		if errors.Is(err, scanner.ErrJellyfinNotConfigured) {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"status":  "error",
				"message": err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"status":  "error",
			"message": err.Error(),
		})
		return
	}

	a.invalidateCatalogCache()
	writeJSON(w, http.StatusOK, summary)
}

func contains(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := [12]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
