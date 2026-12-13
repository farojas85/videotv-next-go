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
	db                  *pgxpool.Pool
	cfg                 config.Config
	r2                  *r2.Client
	telemetry           *telemetry.WorkerPool
	scanner             *scanner.Service
	jellyfinSync        *scanner.JellyfinSyncer
	streamer            *transcode.Streamer
	loginLimiter        *auth.KeyLimiter
	ipLoginLockout      *auth.LockoutGuard
	unknownLoginLockout *auth.LockoutGuard
	pinLimiter          *auth.KeyLimiter
	pinLockout          *auth.LockoutGuard
	transcodeLimiter    *auth.KeyLimiter
	hls                 *transcode.HLSManager
	optimizer           *transcode.Optimizer

	cacheMu sync.RWMutex
	cache   map[string]globalCatalogCache
}

func NewAPI(db *pgxpool.Pool, cfg config.Config, r2Client *r2.Client, tp *telemetry.WorkerPool, sc *scanner.Service, jfSync *scanner.JellyfinSyncer) *API {
	a := &API{
		db:                  db,
		cfg:                 cfg,
		r2:                  r2Client,
		telemetry:           tp,
		scanner:             sc,
		jellyfinSync:        jfSync,
		streamer:            transcode.NewStreamerWithPerUser(cfg.FFmpegPath, cfg.MaxTranscodeConcurrent, cfg.MaxTranscodePerUser, 2),
		loginLimiter:        auth.NewKeyLimiter(rate.Every(6*time.Second), 10),
		ipLoginLockout:      auth.NewLockoutGuard(15, 15*time.Minute, 60*time.Minute, 30*time.Minute),
		unknownLoginLockout: auth.NewLockoutGuard(maxAccountLoginFailures, 15*time.Minute, 60*time.Minute, 30*time.Minute),
		pinLimiter:          auth.NewKeyLimiter(rate.Every(12*time.Second), 5),
		pinLockout:          auth.NewLockoutGuard(5, 15*time.Minute, 60*time.Minute, 30*time.Minute),
		transcodeLimiter:    auth.NewKeyLimiter(rate.Every(15*time.Second), 4),
		cache:               make(map[string]globalCatalogCache),
	}
	a.hls = transcode.NewHLSManager(a.streamer, cfg.HLSCacheDir, time.Duration(cfg.HLSCacheTTLHours)*time.Hour, hlsCacheMaxBytes(cfg.HLSCacheMaxGB))
	a.optimizer = newOptimizerFor(a)
	return a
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
		if a.db != nil {
			access, uerr := a.loadUserAccess(r.Context(), claims.UserID)
			if uerr != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Sesión inválida o usuario inexistente."})
				return
			}
			if !access.IsActive() {
				writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
				return
			}
			tokenSV := claims.SessionVersion
			if tokenSV <= 0 {
				tokenSV = 1
			}
			if tokenSV != access.SessionVersion {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Tu sesión ha sido revocada. Inicia sesión nuevamente."})
				return
			}
			ctx = context.WithValue(ctx, userAccessKey, access)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, _ := r.Context().Value(claimsKey).(*auth.Claims)
		if claims == nil || claims.IsKids {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden."})
			return
		}
		access, ok := getUserAccess(r.Context())
		if !ok {
			var err error
			access, err = a.loadUserAccess(r.Context(), claims.UserID)
			if err != nil {
				writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden."})
				return
			}
		}
		if !access.IsAdmin || !access.IsActive() {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Forbidden."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) Login(w http.ResponseWriter, r *http.Request) {
	clientIP := auth.ClientIPFromRequest(r)

	if a.ipLoginLockout != nil {
		if locked, rem := a.ipLoginLockout.Check(clientIP); locked {
			writeTooManyRequests(w, fmt.Sprintf("Demasiados intentos fallidos desde tu red. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
			return
		}
	}
	if !a.loginLimiter.Allow(clientIP) {
		writeTooManyRequests(w, "Demasiados intentos de inicio de sesión. Intenta nuevamente en unos segundos.", 10*time.Second)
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

	unknownKey := clientIP + ":" + username
	if a.unknownLoginLockout != nil {
		if locked, rem := a.unknownLoginLockout.Check(unknownKey); locked {
			writeTooManyRequests(w, fmt.Sprintf("Cuenta bloqueada temporalmente por demasiados intentos fallidos. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
			return
		}
	}

	var id, name, dbUsername, passHash, subStatus string
	var email *string
	var isAdmin, mustChangePassword, allowKidsProfile bool
	var sessionVersion, failedAttempts, maxProfiles int
	var lockedUntil *time.Time
	var permsRaw []byte
	err := a.db.QueryRow(r.Context(),
		`SELECT id::text, name, username, email, password, subscription_status, is_admin,
		        COALESCE(session_version, 1), COALESCE(failed_login_attempts, 0), locked_until,
		        COALESCE(must_change_password, FALSE), COALESCE(max_profiles, 1),
		        COALESCE(allow_kids_profile, FALSE), catalog_permissions
		 FROM users WHERE username = $1`,
		username,
	).Scan(
		&id, &name, &dbUsername, &email, &passHash, &subStatus, &isAdmin,
		&sessionVersion, &failedAttempts, &lockedUntil, &mustChangePassword,
		&maxProfiles, &allowKidsProfile, &permsRaw,
	)

	if err != nil {
		// Equalize timing with a real cost-12 bcrypt check so non-existent usernames cannot be enumerated.
		auth.DummyBcryptVerify(body.Password)
		if a.ipLoginLockout != nil {
			if locked, rem, _ := a.ipLoginLockout.RecordFailure(clientIP); locked {
				writeTooManyRequests(w, fmt.Sprintf("Demasiados intentos fallidos desde tu red. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
				return
			}
		}
		if a.unknownLoginLockout != nil {
			if locked, rem, _ := a.unknownLoginLockout.RecordFailure(unknownKey); locked {
				writeTooManyRequests(w, fmt.Sprintf("Cuenta bloqueada temporalmente por demasiados intentos fallidos. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
				return
			}
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario o contraseña incorrectos"})
		return
	}

	// Enforce persisted account lockout before running bcrypt.
	if lockedUntil != nil && time.Now().Before(*lockedUntil) {
		rem := time.Until(*lockedUntil)
		writeTooManyRequests(w, fmt.Sprintf("Cuenta bloqueada temporalmente por demasiados intentos fallidos. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
		return
	}

	if !auth.VerifyBcrypt(body.Password, passHash) {
		nextAttempts := failedAttempts + 1
		lockDur := computeAccountLockoutDuration(nextAttempts)
		if lockDur > 0 {
			until := time.Now().Add(lockDur)
			_, _ = a.db.Exec(r.Context(),
				`UPDATE users SET failed_login_attempts = $1, locked_until = $2, last_failed_login_at = NOW(), updated_at = NOW() WHERE id = $3`,
				nextAttempts, until, id,
			)
			if a.ipLoginLockout != nil {
				_, _, _ = a.ipLoginLockout.RecordFailure(clientIP)
			}
			writeTooManyRequests(w, fmt.Sprintf("Cuenta bloqueada temporalmente por demasiados intentos fallidos. Intenta nuevamente en %s.", formatRetryMinutes(lockDur)), lockDur)
			return
		}
		_, _ = a.db.Exec(r.Context(),
			`UPDATE users SET failed_login_attempts = $1, last_failed_login_at = NOW(), updated_at = NOW() WHERE id = $2`,
			nextAttempts, id,
		)
		if a.ipLoginLockout != nil {
			if locked, rem, _ := a.ipLoginLockout.RecordFailure(clientIP); locked {
				writeTooManyRequests(w, fmt.Sprintf("Demasiados intentos fallidos desde tu red. Intenta nuevamente en %s.", formatRetryMinutes(rem)), rem)
				return
			}
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario o contraseña incorrectos"})
		return
	}

	if subStatus != "" && subStatus != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	// Flag seeded admin accounts still using the known default password so the UI forces rotation.
	if isAdmin && body.Password == knownSeededAdminPass {
		mustChangePassword = true
	}

	// Reset failed attempt counters upon successful authentication.
	if failedAttempts > 0 || lockedUntil != nil || (isAdmin && body.Password == knownSeededAdminPass) {
		_, _ = a.db.Exec(r.Context(),
			`UPDATE users SET failed_login_attempts = 0, locked_until = NULL, last_failed_login_at = NULL, must_change_password = $1, updated_at = NOW() WHERE id = $2`,
			mustChangePassword, id,
		)
	}
	if a.unknownLoginLockout != nil {
		a.unknownLoginLockout.Reset(unknownKey)
	}

	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, err := auth.SignTokenWithOptions(a.cfg.JWTSecret, auth.TokenOptions{
		UserID:         id,
		Username:       dbUsername,
		IsAdmin:        isAdmin,
		SessionVersion: sessionVersion,
	}, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo generar la sesión."})
		return
	}

	maxProfiles = NormalizeMaxProfiles(maxProfiles)
	perms := ParseCatalogPermissions(permsRaw)
	profiles, _, _ := a.fetchAllowedUserProfiles(r.Context(), id, maxProfiles, allowKidsProfile)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "success",
		"token":                tok,
		"expires_in":           int(ttl.Seconds()),
		"must_change_password": mustChangePassword,
		"user": map[string]any{
			"id":                   id,
			"name":                 name,
			"username":             dbUsername,
			"email":                email,
			"subscription_status":  subStatus,
			"is_admin":             isAdmin,
			"must_change_password": mustChangePassword,
			"max_profiles":         maxProfiles,
			"allow_kids_profile":   allowKidsProfile,
			"catalog_permissions":  perms,
		},
		"profiles": profiles,
	})
}

func (a *API) Me(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, ok := getUserAccess(r.Context())
	if !ok {
		var err error
		access, err = a.loadUserAccess(r.Context(), claims.UserID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}
	profiles, _, _ := a.fetchAllowedUserProfiles(r.Context(), claims.UserID, access.MaxProfiles, access.AllowKidsProfile)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               "success",
		"must_change_password": access.MustChangePassword,
		"active_profile_id":    claims.ProfileID,
		"active_is_kids":       claims.IsKids,
		"user": map[string]any{
			"id":                   access.ID,
			"name":                 access.Name,
			"username":             access.Username,
			"email":                access.Email,
			"subscription_status":  access.SubscriptionStatus,
			"is_admin":             access.IsAdmin,
			"must_change_password": access.MustChangePassword,
			"max_profiles":         access.MaxProfiles,
			"allow_kids_profile":   access.AllowKidsProfile,
			"catalog_permissions":  access.Permissions,
		},
		"profiles": profiles,
	})
}

func (a *API) fetchAllUserProfileRows(ctx context.Context, userID string) ([]userProfileRow, error) {
	rows, err := a.db.Query(ctx,
		`SELECT id::text, name, avatar_url, is_kids, (pin IS NOT NULL AND pin <> '') AS has_pin, preferences, created_at
		 FROM profiles WHERE user_id = $1 ORDER BY created_at ASC, id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []userProfileRow{}
	for rows.Next() {
		var p userProfileRow
		var prefsRaw []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.AvatarURL, &p.IsKids, &p.HasPin, &prefsRaw, &p.CreatedAt); err != nil {
			continue
		}
		var prefs any
		_ = json.Unmarshal(prefsRaw, &prefs)
		p.Preferences = prefs
		out = append(out, p)
	}
	return out, nil
}

func profileRowsToMaps(rows []userProfileRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, p := range rows {
		out = append(out, map[string]any{
			"id":          p.ID,
			"name":        p.Name,
			"avatar_url":  p.AvatarURL,
			"is_kids":     p.IsKids,
			"has_pin":     p.HasPin,
			"preferences": p.Preferences,
		})
	}
	return out
}

func (a *API) fetchAllowedUserProfiles(ctx context.Context, userID string, maxProfiles int, allowKids bool) ([]map[string]any, int, error) {
	all, err := a.fetchAllUserProfileRows(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	allowed := filterAllowedProfiles(all, maxProfiles, allowKids)
	return profileRowsToMaps(allowed), len(all), nil
}

func (a *API) ListProfiles(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, ok := getUserAccess(r.Context())
	if !ok {
		var err error
		access, err = a.loadUserAccess(r.Context(), claims.UserID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
	}
	profiles, totalCount, err := a.fetchAllowedUserProfiles(r.Context(), claims.UserID, access.MaxProfiles, access.AllowKidsProfile)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to load profiles."})
		return
	}
	canCreateMore := len(profiles) < access.MaxProfiles && totalCount < MaxProfilesPerUser
	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "success",
		"max_profiles":       access.MaxProfiles,
		"allow_kids_profile": access.AllowKidsProfile,
		"profiles_count":     len(profiles),
		"can_create_more":    canCreateMore,
		"data":               profiles,
	})
}

func (a *API) CreateProfile(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	if claims.IsKids {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Debes salir del perfil infantil con PIN antes de crear perfiles."})
		return
	}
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

	if access, ok := getUserAccess(r.Context()); ok {
		if body.IsKids && !access.AllowKidsProfile {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"status":  "error",
				"code":    "kids_profile_disabled",
				"message": "Tu cuenta no tiene habilitado el perfil infantil (Kids). Contacta al administrador.",
			})
			return
		}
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

	// Lock user row to prevent TOCTOU race on per-user profile limit and Kids policy
	var maxProfiles int
	var allowKids bool
	if err := tx.QueryRow(r.Context(),
		`SELECT COALESCE(max_profiles, 1), COALESCE(allow_kids_profile, FALSE) FROM users WHERE id = $1 FOR UPDATE`,
		claims.UserID,
	).Scan(&maxProfiles, &allowKids); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "User not found."})
		return
	}
	maxProfiles = NormalizeMaxProfiles(maxProfiles)

	if body.IsKids && !allowKids {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"status":  "error",
			"code":    "kids_profile_disabled",
			"message": "Tu cuenta no tiene habilitado el perfil infantil (Kids). Contacta al administrador.",
		})
		return
	}

	var totalCount, usableCount int
	_ = tx.QueryRow(r.Context(),
		`SELECT COUNT(*), COUNT(*) FILTER (WHERE $2 OR is_kids = FALSE) FROM profiles WHERE user_id = $1`,
		claims.UserID, allowKids,
	).Scan(&totalCount, &usableCount)
	if usableCount >= maxProfiles {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"status":  "error",
			"code":    "profile_limit_reached",
			"message": fmt.Sprintf("Has alcanzado el límite de %d perfil(es) permitido(s) para tu cuenta.", maxProfiles),
		})
		return
	}
	if totalCount >= MaxProfilesPerUser {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"status":  "error",
			"code":    "profile_limit_reached",
			"message": "Has alcanzado el límite máximo de 5 perfiles permitidos en el sistema.",
		})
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
			"id":          newID,
			"name":        strings.TrimSpace(body.Name),
			"is_kids":     body.IsKids,
			"has_pin":     pinHash != nil,
			"preferences": map[string]any{"audio_language": "es"},
		},
	})
}

func (a *API) DeleteProfile(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	if claims.IsKids {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Debes salir del perfil infantil con PIN antes de eliminar perfiles."})
		return
	}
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

	var maxProfiles int
	var allowKids bool
	if err := tx.QueryRow(r.Context(),
		`SELECT COALESCE(max_profiles, 1), COALESCE(allow_kids_profile, FALSE) FROM users WHERE id = $1 FOR UPDATE`,
		claims.UserID,
	).Scan(&maxProfiles, &allowKids); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "User not found."})
		return
	}
	maxProfiles = NormalizeMaxProfiles(maxProfiles)

	pRows, err := tx.Query(r.Context(),
		`SELECT id::text, name, avatar_url, is_kids, (pin IS NOT NULL AND pin <> '') AS has_pin
		 FROM profiles WHERE user_id = $1 ORDER BY created_at ASC, id ASC`,
		claims.UserID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	allProfiles := []userProfileRow{}
	for pRows.Next() {
		var pr userProfileRow
		if scanErr := pRows.Scan(&pr.ID, &pr.Name, &pr.AvatarURL, &pr.IsKids, &pr.HasPin); scanErr == nil {
			allProfiles = append(allProfiles, pr)
		}
	}
	pRows.Close()

	_, allowed, denyCode, denyMsg := evaluateProfileAccess(allProfiles, profileID, maxProfiles, allowKids)
	if !allowed {
		if denyCode == "profile_not_found" {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
			return
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": denyCode, "message": denyMsg})
		return
	}

	activeProfiles := filterAllowedProfiles(allProfiles, maxProfiles, allowKids)
	if len(activeProfiles) <= 1 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Cannot delete the last profile."})
		return
	}

	var pinHash *string
	err = tx.QueryRow(r.Context(), `SELECT pin FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID).Scan(&pinHash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}
	if status, msg, rem := a.verifyProfilePinWithLockout(claims.UserID, profileID, body.CurrentPin, pinHash); status != http.StatusOK {
		if status == http.StatusTooManyRequests {
			writeTooManyRequests(w, msg, rem)
			return
		}
		writeJSON(w, status, map[string]string{"status": "error", "message": "Current PIN required."})
		return
	}

	_, _ = tx.Exec(r.Context(), `DELETE FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID)
	_ = tx.Commit(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Profile deleted."})
}

func (a *API) VerifyPin(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	profileID := chi.URLParam(r, "id")

	var body struct {
		Pin      string `json:"pin"`
		Action   string `json:"action"` // "enter" (default) or "exit" (unlocks kids session)
		Client   string `json:"client"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Pin == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "PIN required."})
		return
	}

	isExitAction := strings.EqualFold(strings.TrimSpace(body.Action), "exit") || (claims.ProfileID == profileID && claims.IsKids)

	access, ok := getUserAccess(r.Context())
	if !ok {
		var err error
		access, err = a.loadUserAccess(r.Context(), claims.UserID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
	}

	if !isExitAction {
		allProfiles, err := a.fetchAllUserProfileRows(r.Context(), claims.UserID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudieron cargar los perfiles."})
			return
		}
		if _, allowed, denyCode, denyMsg := evaluateProfileAccess(allProfiles, profileID, access.MaxProfiles, access.AllowKidsProfile); !allowed {
			if denyCode == "profile_not_found" {
				writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
				return
			}
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": denyCode, "message": denyMsg})
			return
		}
	}

	var pinHash *string
	var isKids bool
	err := a.db.QueryRow(r.Context(), `SELECT pin, is_kids FROM profiles WHERE id = $1 AND user_id = $2`, profileID, claims.UserID).Scan(&pinHash, &isKids)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}
	if status, msg, rem := a.verifyProfilePinWithLockout(claims.UserID, profileID, body.Pin, pinHash); status != http.StatusOK {
		if status == http.StatusTooManyRequests {
			writeTooManyRequests(w, msg, rem)
			return
		}
		writeJSON(w, status, map[string]string{"status": "error", "message": msg})
		return
	}

	// Issue an updated server-signed JWT reflecting either entering the profile or exiting Kids lock.
	sv := access.SessionVersion
	nextProfileID := profileID
	nextIsKids := isKids
	if isExitAction {
		// Exiting a Kids profile with its PIN unlocks profile selection
		nextProfileID = ""
		nextIsKids = false
	}
	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, signErr := auth.SignTokenWithOptions(a.cfg.JWTSecret, auth.TokenOptions{
		UserID:         claims.UserID,
		Username:       claims.Username,
		IsAdmin:        claims.IsAdmin,
		SessionVersion: sv,
		ProfileID:      nextProfileID,
		IsKids:         nextIsKids,
	}, ttl)
	if signErr != nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "PIN verified."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"message":    "PIN verified.",
		"token":      tok,
		"expires_in": int(ttl.Seconds()),
	})
}

type resolvedProfile struct {
	ID          string
	Name        string
	AvatarURL   *string
	IsKids      bool
	HasPin      bool
	Preferences map[string]any
}

var errProfileSelectionRequired = errors.New("profile selection required")

func (a *API) resolveProfileDetails(ctx context.Context, userID string, r *http.Request) (resolvedProfile, error) {
	claims, _ := ctx.Value(claimsKey).(*auth.Claims)
	access, ok := getUserAccess(ctx)
	if !ok {
		var err error
		access, err = a.loadUserAccess(ctx, userID)
		if err != nil {
			return resolvedProfile{}, err
		}
	}

	allProfiles, err := a.fetchAllUserProfileRows(ctx, userID)
	if err != nil {
		return resolvedProfile{}, err
	}
	allowed := filterAllowedProfiles(allProfiles, access.MaxProfiles, access.AllowKidsProfile)
	allowedByID := make(map[string]userProfileRow, len(allowed))
	for _, ap := range allowed {
		allowedByID[ap.ID] = ap
	}

	// 1. Server-bound profile in JWT takes strict precedence (prevents client-side Kids bypass)
	//    and MUST still be permitted under current max_profiles / allow_kids_profile policy.
	if claims != nil && strings.TrimSpace(claims.ProfileID) != "" {
		ap, found := allowedByID[claims.ProfileID]
		if !found {
			return resolvedProfile{}, errProfileSelectionRequired
		}
		p := resolvedProfile{
			ID:          ap.ID,
			Name:        ap.Name,
			AvatarURL:   ap.AvatarURL,
			IsKids:      ap.IsKids,
			HasPin:      ap.HasPin,
			Preferences: preferencesToMap(ap.Preferences),
		}
		// Never downgrade Kids restriction if token claims Kids.
		if claims.IsKids {
			p.IsKids = true
		}
		return p, nil
	}

	// 2. For newly logged-in tokens not yet bound to a profile, honor explicit profile selector
	//    only if it is currently allowed under user policy and does NOT require a PIN.
	reqProfile := strings.TrimSpace(r.Header.Get("X-Profile-Id"))
	if reqProfile == "" {
		reqProfile = strings.TrimSpace(r.URL.Query().Get("profile_id"))
	}
	if reqProfile != "" {
		ap, found := allowedByID[reqProfile]
		if !found {
			return resolvedProfile{}, errProfileSelectionRequired
		}
		if ap.HasPin && !ap.IsKids {
			return resolvedProfile{}, errProfileSelectionRequired
		}
		return resolvedProfile{
			ID:          ap.ID,
			Name:        ap.Name,
			AvatarURL:   ap.AvatarURL,
			IsKids:      ap.IsKids,
			HasPin:      ap.HasPin,
			Preferences: preferencesToMap(ap.Preferences),
		}, nil
	}

	// 3. No profile bound and no profile header: auto-select only if there is exactly 1 allowed
	//    profile without a PIN; otherwise fail closed and require explicit selection.
	if len(allowed) == 1 && !allowed[0].HasPin {
		return resolvedProfile{
			ID:          allowed[0].ID,
			Name:        allowed[0].Name,
			AvatarURL:   allowed[0].AvatarURL,
			IsKids:      allowed[0].IsKids,
			HasPin:      allowed[0].HasPin,
			Preferences: preferencesToMap(allowed[0].Preferences),
		}, nil
	}
	return resolvedProfile{}, errProfileSelectionRequired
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
		if errors.Is(err, errProfileSelectionRequired) {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": "profile_required", "message": "Selecciona un perfil para continuar."})
			return
		}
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
			"id":                 access.ID,
			"name":               access.Name,
			"username":           access.Username,
			"is_admin":           access.IsAdmin,
			"max_profiles":       access.MaxProfiles,
			"allow_kids_profile": access.AllowKidsProfile,
		},
		"profile": map[string]any{
			"id":          profileID,
			"name":        profileName,
			"avatar_url":  prof.AvatarURL,
			"is_kids":     isKids,
			"has_pin":     prof.HasPin,
			"preferences": prof.Preferences,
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

	var (
		newest      []MediaItem
		trending    []MediaItem
		recommended []MediaItem
		adultItems  []MediaItem
		movies      []MediaItem
		series      []MediaItem
	)
	genresList := []string{"Acción", "Animación", "Comedia", "Drama", "Ciencia Ficción", "Terror", "Aventura", "Suspenso"}
	genreResults := make([][]MediaItem, len(genresList))

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(6)

	g.Go(func() error {
		var err error
		newest, err = queryStandard("", "synced_at DESC", 240, 16)
		return err
	})
	g.Go(func() error {
		trending, _ = queryStandard("", "COALESCE((metadata->>'VoteAverage')::float, 0) DESC, year DESC NULLS LAST, synced_at DESC", 240, 16)
		return nil
	})
	g.Go(func() error {
		recommended, _ = queryStandard("", "year DESC NULLS LAST, title ASC", 240, 16)
		return nil
	})
	g.Go(func() error {
		adultItems, _ = queryAdult(500, 40)
		return nil
	})
	if perms.Movies {
		g.Go(func() error {
			movies, _ = queryStandard("type = 'Movie'", "year DESC NULLS LAST, synced_at DESC", 150, 40)
			return nil
		})
	} else {
		movies = []MediaItem{}
	}
	if perms.Series {
		g.Go(func() error {
			series, _ = queryStandard("type = 'Series'", "year DESC NULLS LAST, synced_at DESC", 1000, 40)
			return nil
		})
	} else {
		series = []MediaItem{}
	}
	for idx, gname := range genresList {
		i := idx
		genre := gname
		g.Go(func() error {
			_ = gctx
			items, _ := queryStandard("genres @> '\""+genre+"\"'::jsonb", "year DESC NULLS LAST, synced_at DESC", 200, 12)
			genreResults[i] = items
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return globalCatalogCache{}, err
	}

	if movies == nil {
		movies = []MediaItem{}
	}
	if series == nil {
		series = []MediaItem{}
	}
	if trending == nil {
		trending = []MediaItem{}
	}
	if newest == nil {
		newest = []MediaItem{}
	}
	if recommended == nil {
		recommended = []MediaItem{}
	}
	if adultItems == nil {
		adultItems = []MediaItem{}
	}

	featured := []MediaItem{}
	if len(newest) > 0 {
		limit := len(newest)
		if limit > 5 {
			limit = 5
		}
		featured = append(featured, newest[:limit]...)
	} else if len(adultItems) > 0 {
		limit := len(adultItems)
		if limit > 5 {
			limit = 5
		}
		featured = append(featured, adultItems[:limit]...)
	}

	byGenre := []map[string]any{}
	for i, gname := range genresList {
		if len(genreResults[i]) > 0 {
			byGenre = append(byGenre, map[string]any{"genre": gname, "items": genreResults[i]})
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

func selectSeriesEpisode(episodes []EpisodeDTO, itemID, requestedEpID string) (active *EpisodeDTO, next *EpisodeDTO) {
	if len(episodes) == 0 {
		return nil, nil
	}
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
	active = &epCopy
	if activeIdx+1 < len(episodes) {
		nextCopy := episodes[activeIdx+1]
		next = &nextCopy
	}
	return active, next
}

func (a *API) ShowStream(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}

	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, ok := getUserAccess(r.Context())
	if !ok {
		var err error
		access, err = a.loadUserAccess(r.Context(), claims.UserID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "User not found."})
			return
		}
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	prof, err := a.resolveProfileDetails(r.Context(), claims.UserID, r)
	if err != nil || prof.ID == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": "profile_required", "message": "Selecciona un perfil válido antes de reproducir."})
		return
	}
	profileID, isKids := prof.ID, prof.IsKids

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
	mediaPath := metadataString(it.Metadata, "Path")

	if it.Type == "Series" {
		if eps, epsErr := a.fetchSeriesEpisodesForItem(r.Context(), it, access.Permissions, isKids); epsErr == nil && len(eps) > 0 {
			episodes = eps
			requestedEpID := strings.TrimSpace(r.URL.Query().Get("episode_id"))
			activeEpisode, nextEpisode = selectSeriesEpisode(episodes, itemID, requestedEpID)
			if activeEpisode != nil {
				playableItemID = activeEpisode.JellyfinItemID
				if activeEpisode.R2Key != "" {
					mediaPath = activeEpisode.R2Key
				}
			}
		}
	}

	r2Key := r2.KeyFromMediaPath(mediaPath)
	if r2Key == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Archivo de video no disponible para este título."})
		return
	}

	var posSec int
	var pct float64
	_ = a.db.QueryRow(r.Context(),
		`SELECT position_seconds, percentage FROM watch_history WHERE profile_id = $1 AND jellyfin_item_id = $2`,
		profileID, playableItemID,
	).Scan(&posSec, &pct)

	// Never embed JELLYFIN_API_KEY in client responses; only expose validated external DemoHlsUrl if configured.
	var fallbackHLSVal any
	if demoHLS := metadataString(it.Metadata, "DemoHlsUrl"); demoHLS != "" && validateHTTPURL(demoHLS) {
		fallbackHLSVal = demoHLS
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
	applyDeviceCapabilities(r, &clientProfile)
	preferredAudioLang := extractPreferredAudioLanguage(r, prof.Preferences)
	requestedAudioIdx := parseOptionalIntQuery(r, "audio_stream_index")
	requestedAudioOrder := parseOptionalIntQuery(r, "audio_track_order")
	audioSel := resolveAudioSelection(activeMeta, requestedAudioIdx, requestedAudioOrder, preferredAudioLang)

	selectedAudioCodec := ""
	selectedTrackOrder := 0
	if audioSel.Selected != nil {
		selectedAudioCodec = audioSel.Selected.Codec
		selectedTrackOrder = audioSel.Selected.TrackOrder
	}

	mediaProfile := extractMediaProfileWithAudio(activeMeta, r2Key, selectedAudioCodec)
	if mediaProfile.DurationSeconds == 0 && activeEpisode != nil && activeEpisode.DurationSeconds > 0 {
		mediaProfile.DurationSeconds = activeEpisode.DurationSeconds
	}
	decision := transcode.DecidePlayback(mediaProfile, clientProfile)
	decision = applyWebMultiAudioDecision(decision, mediaProfile, clientProfile, audioSel)

	// Prefer the pre-built H.264 + AAC (+faststart) copy whenever the original would need live work.
	usingOptimized := false
	if decision.Mode != "direct" && decision.Mode != "hls" {
		if optKey := optimizedKeyFor(activeMeta, r2Key); optKey != "" {
			optMedia := mediaProfile
			optMedia.Container, optMedia.VideoCodec, optMedia.AudioCodec = "mp4", "h264", "aac"
			optSel := audioSel
			if audioSel.Selected != nil {
				sel := *audioSel.Selected
				sel.Codec = "aac"
				optSel.Selected = &sel
			}
			optDecision := applyWebMultiAudioDecision(transcode.DecidePlayback(optMedia, clientProfile), optMedia, clientProfile, optSel)
			if optDecision.Mode == "direct" {
				optDecision.Reason = "Reproducción directa de la versión optimizada H.264 + AAC en Cloudflare R2 (0% CPU)."
			}
			r2Key, mediaProfile, decision, usingOptimized = optKey, optMedia, optDecision, true
		}
	}

	// Issue short-lived, user-bound, revocable stream tokens using isolated STREAM_TOKEN_SECRET.
	// Allow force=transcode when direct play is unsupported, for admins, for multi-audio files
	// (so native players unable to switch embedded tracks can fall back cleanly), or for non-universal containers/codecs.
	isUniversalMP4 := strings.EqualFold(mediaProfile.Container, "mp4") &&
		(mediaProfile.VideoCodec == "" || strings.EqualFold(mediaProfile.VideoCodec, "h264") || strings.EqualFold(mediaProfile.VideoCodec, "avc") || strings.EqualFold(mediaProfile.VideoCodec, "avc1"))
	tokenCtx := streamTokenContext{
		ItemID:              playableItemID,
		UserID:              access.ID,
		SessionVersion:      access.SessionVersion,
		ProfileID:           profileID,
		IsKids:              isKids,
		R2Key:               r2Key,
		AudioTrackOrder:     selectedTrackOrder,
		AllowForceTranscode: !decision.CanDirectPlay || access.IsAdmin || !isUniversalMP4 || audioSel.HasMultiple,
	}
	directStreamURL := a.buildDirectStreamURL(r, tokenCtx)
	hlsStreamURL := a.buildHLSStreamURL(tokenCtx, decision, mediaProfile)
	legacyMP4URL := a.buildCompatibleStreamURL(tokenCtx, decision, mediaProfile)
	// Web (and clients passing ?stream_format=hls) use 6 s HLS segments; already-compiled APKs
	// append "&force=transcode&start=..." expecting a query-string URL (/transcode?st=...).
	useHLSCompat := clientProfile.Client == "web" || strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("stream_format")), "hls")
	compatibleStreamURL := legacyMP4URL
	compatibleFormat := "mp4"
	if useHLSCompat {
		compatibleStreamURL = hlsStreamURL
		compatibleFormat = "hls"
	}

	streamPayload := map[string]any{
		"recommended_mode":            decision.Mode,
		"can_direct_play":             decision.CanDirectPlay,
		"allow_force_transcode":       tokenCtx.AllowForceTranscode,
		"reason":                      decision.Reason,
		"direct_stream_url":           directStreamURL,
		"compatible_stream_url":       compatibleStreamURL,
		"compatible_stream_format":    compatibleFormat,
		"hls_stream_url":              hlsStreamURL,
		"legacy_mp4_stream_url":       legacyMP4URL,
		"optimized":                   usingOptimized,
		"max_height":                  decision.MaxHeight,
		"fallback_hls_url":            fallbackHLSVal,
		"selected_audio_stream_index": audioSel.SelectedStreamIndex,
		"selected_audio_track_order":  audioSel.SelectedTrackOrder,
		"preferred_audio_language":    audioSel.PreferredLanguage,
		"has_multiple_audio_tracks":   audioSel.HasMultiple,
		"audio_tracks":                audioSel.Tracks,
		"media_info":                  mediaProfile,
		"client_profile":              clientProfile,
	}
	if subTracks, ok := activeMeta["SubtitleTracks"]; ok {
		streamPayload["subtitle_tracks"] = subTracks
	}
	if extSubs := a.resolveExternalSubtitles(r.Context(), activeMeta); len(extSubs) > 0 {
		streamPayload["external_subtitles"] = extSubs
	}
	if previewKey, ok := it.Metadata["PreviewKey"].(string); ok && strings.TrimSpace(previewKey) != "" {
		if previewURL, perr := a.r2.PresignGet(r.Context(), previewKey, a.streamTokenTTL()); perr == nil && previewURL != "" {
			streamPayload["preview_url"] = previewURL
		}
	}

	it.Metadata = nil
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

	if claims.ProfileID != "" && body.ProfileID != claims.ProfileID {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Profile mismatch for active session."})
		return
	}
	access, ok := getUserAccess(r.Context())
	if !ok {
		var aerr error
		access, aerr = a.loadUserAccess(r.Context(), claims.UserID)
		if aerr != nil || !access.IsActive() {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta no está activa."})
			return
		}
	}
	allProfiles, perr := a.fetchAllUserProfileRows(r.Context(), claims.UserID)
	if perr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to verify profile."})
		return
	}
	if _, allowed, denyCode, denyMsg := evaluateProfileAccess(allProfiles, body.ProfileID, access.MaxProfiles, access.AllowKidsProfile); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": denyCode, "message": denyMsg})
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

	if claims.ProfileID != "" && body.ProfileID != claims.ProfileID {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Profile mismatch for active session."})
		return
	}

	allProfiles, perr := a.fetchAllUserProfileRows(r.Context(), claims.UserID)
	if perr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to verify profile."})
		return
	}
	profRow, allowed, denyCode, denyMsg := evaluateProfileAccess(allProfiles, body.ProfileID, access.MaxProfiles, access.AllowKidsProfile)
	if !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": denyCode, "message": denyMsg})
		return
	}
	isKids := profRow.IsKids
	if claims.IsKids {
		isKids = true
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
		if !validateHTTPURL(pu) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La URL del póster debe usar http:// o https://."})
			return
		}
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
	if summary != nil && a.optimizer != nil {
		items := summary.Items
		go func() {
			for _, it := range items {
				if it.Error == "" && it.ItemID != "" {
					a.enqueueOptimize(context.Background(), it.ItemID)
				}
			}
		}()
	}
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
	if !validateHTTPURL(body.PosterURL) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La URL del póster debe usar http:// o https://."})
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
	if res != nil {
		// Background: universal H.264/AAC +faststart copy and VTT subtitles in R2.
		go a.enqueueOptimize(context.Background(), res.ItemID)
	}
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
