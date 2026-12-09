package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"videotv-backend/internal/auth"
)

var usernameRegex = regexp.MustCompile(`^[a-z0-9._-]{3,40}$`)

func NormalizeUsername(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func IsValidUsername(u string) bool {
	return usernameRegex.MatchString(u)
}

// CatalogPermissions controls which catalogs a user account may access.
// Adult (+18) is disabled by default for ALL accounts (including admins) until explicitly enabled.
type CatalogPermissions struct {
	Movies bool `json:"movies"`
	Series bool `json:"series"`
	Adult  bool `json:"adult"`
}

type CatalogPermissionsInput struct {
	Movies *bool `json:"movies"`
	Series *bool `json:"series"`
	Adult  *bool `json:"adult"`
}

func DefaultCatalogPermissions() CatalogPermissions {
	return CatalogPermissions{
		Movies: true,
		Series: true,
		Adult:  false,
	}
}

// ParseCatalogPermissions decodes the users.catalog_permissions JSONB column,
// always defaulting Adult to false when absent or NULL.
func ParseCatalogPermissions(raw []byte) CatalogPermissions {
	perms := DefaultCatalogPermissions()
	if len(raw) == 0 {
		return perms
	}
	var in CatalogPermissionsInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return perms
	}
	return NormalizeCatalogPermissions(&in, perms)
}

func NormalizeCatalogPermissions(in *CatalogPermissionsInput, base CatalogPermissions) CatalogPermissions {
	out := base
	if in == nil {
		return out
	}
	if in.Movies != nil {
		out.Movies = *in.Movies
	}
	if in.Series != nil {
		out.Series = *in.Series
	}
	if in.Adult != nil {
		out.Adult = *in.Adult
	}
	return out
}

// EnsureSchema idempotently adds columns/indexes needed for username-only login,
// adult catalog, and user permissions so existing production databases upgrade safely on startup.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return nil
	}
	stmts := []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS catalog_permissions JSONB NULL`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS username VARCHAR(64)`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS session_version INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS failed_login_attempts INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS locked_until TIMESTAMP NULL`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS last_failed_login_at TIMESTAMP NULL`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE users ALTER COLUMN email DROP NOT NULL`,
		`UPDATE users
		 SET username = 'admin'
		 WHERE (username IS NULL OR TRIM(username) = '')
		   AND (LOWER(COALESCE(email, '')) = 'admin@videotv.app' OR is_admin = TRUE)
		   AND NOT EXISTS (SELECT 1 FROM users u2 WHERE u2.username = 'admin')`,
		`WITH base_names AS (
		    SELECT
		        id,
		        COALESCE(
		            NULLIF(
		                REGEXP_REPLACE(
		                    LOWER(SPLIT_PART(COALESCE(email, name, 'user'), '@', 1)),
		                    '[^a-z0-9._-]',
		                    '',
		                    'g'
		                ),
		                ''
		            ),
		            'user'
		        ) AS base_u
		    FROM users
		    WHERE username IS NULL OR TRIM(username) = ''
		),
		numbered AS (
		    SELECT id, base_u, ROW_NUMBER() OVER (PARTITION BY base_u ORDER BY id) AS rn
		    FROM base_names
		)
		UPDATE users u
		SET username = CASE
		    WHEN n.rn = 1 AND NOT EXISTS (SELECT 1 FROM users ex WHERE ex.username = n.base_u)
		        THEN n.base_u
		    ELSE LEFT(n.base_u, 52) || '_' || SUBSTR(REPLACE(u.id::text, '-', ''), 1, 8)
		END
		FROM numbered n
		WHERE u.id = n.id`,
		`UPDATE users SET username = REGEXP_REPLACE(LOWER(TRIM(username)), '\s+', '', 'g') WHERE username IS NOT NULL`,
		`ALTER TABLE users ALTER COLUMN username SET NOT NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username_unique ON users (username)`,
		`ALTER TABLE media_catalog ADD COLUMN IF NOT EXISTS is_adult BOOLEAN NOT NULL DEFAULT FALSE`,
		`CREATE INDEX IF NOT EXISTS idx_media_catalog_is_adult ON media_catalog (is_adult)`,
		`CREATE INDEX IF NOT EXISTS idx_media_catalog_adult_type_synced ON media_catalog (is_adult, type, synced_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_media_catalog_adult_type_year_synced ON media_catalog (is_adult, type, year DESC, synced_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_media_catalog_rating ON media_catalog (rating)`,
		`CREATE INDEX IF NOT EXISTS idx_watch_history_profile_active ON watch_history (profile_id, completed, last_watched_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_my_list_profile_added ON my_list (profile_id, added_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_profiles_user_created ON profiles (user_id, created_at ASC)`,
		`UPDATE media_catalog
		 SET is_adult = TRUE
		 WHERE is_adult = FALSE
		   AND (
		     COALESCE(metadata->>'Path', '') ILIKE 'adult/%'
		     OR COALESCE(metadata->>'Path', '') ILIKE '/adult/%'
		     OR COALESCE(metadata->>'Path', '') ILIKE '/media/adult/%'
		   )`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

type userAccess struct {
	ID                  string
	Name                string
	Username            string
	Email               *string
	IsAdmin             bool
	SubscriptionStatus  string
	SessionVersion      int
	MustChangePassword  bool
	FailedLoginAttempts int
	LockedUntil         *time.Time
	Permissions         CatalogPermissions
}

func (u userAccess) IsActive() bool {
	return u.SubscriptionStatus == "" || u.SubscriptionStatus == "active"
}

func (a *API) loadUserAccess(ctx context.Context, userID string) (userAccess, error) {
	var u userAccess
	var permsRaw []byte
	err := a.db.QueryRow(ctx,
		`SELECT id::text, name, username, email, is_admin, subscription_status,
		        COALESCE(session_version, 1), COALESCE(must_change_password, FALSE),
		        COALESCE(failed_login_attempts, 0), locked_until, catalog_permissions
		 FROM users WHERE id = $1`,
		userID,
	).Scan(
		&u.ID, &u.Name, &u.Username, &u.Email, &u.IsAdmin, &u.SubscriptionStatus,
		&u.SessionVersion, &u.MustChangePassword, &u.FailedLoginAttempts, &u.LockedUntil, &permsRaw,
	)
	if err != nil {
		return userAccess{}, err
	}
	u.Permissions = ParseCatalogPermissions(permsRaw)
	return u, nil
}

func canProfileAccessMedia(perms CatalogPermissions, isKids bool, isAdult bool, mediaType string, rating *string) (bool, string) {
	if isAdult {
		if isKids {
			return false, "El contenido para adultos (+18) está bloqueado en perfiles infantiles."
		}
		if !perms.Adult {
			return false, "Tu cuenta no cuenta con privilegios para acceder al catálogo de adultos (+18)."
		}
		return true, ""
	}

	switch mediaType {
	case "Movie":
		if !perms.Movies {
			return false, "Tu cuenta no tiene privilegios para acceder al catálogo de películas."
		}
	case "Series":
		if !perms.Series {
			return false, "Tu cuenta no tiene privilegios para acceder al catálogo de series."
		}
	default:
		// Fail closed on unknown media types
		return false, "Tipo de contenido no autorizado."
	}

	if isKids && (rating == nil || !contains(kidsRatings, *rating)) {
		return false, "Contenido bloqueado por el filtro de control parental infantil."
	}
	return true, ""
}

type adminUserDTO struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name"`
	Username            string             `json:"username"`
	Email               *string            `json:"email,omitempty"`
	IsAdmin             bool               `json:"is_admin"`
	SubscriptionStatus  string             `json:"subscription_status"`
	CatalogPermissions  CatalogPermissions `json:"catalog_permissions"`
	ProfilesCount       int                `json:"profiles_count"`
	FailedLoginAttempts int                `json:"failed_login_attempts"`
	LockedUntil         *string            `json:"locked_until,omitempty"`
	IsLocked            bool               `json:"is_locked"`
	MustChangePassword  bool               `json:"must_change_password"`
	CreatedAt           *string            `json:"created_at,omitempty"`
}

func (a *API) fetchAdminUserByID(ctx context.Context, id string) (*adminUserDTO, error) {
	var dto adminUserDTO
	var permsRaw []byte
	var createdAt, lockedUntil *time.Time
	err := a.db.QueryRow(ctx,
		`SELECT u.id::text, u.name, u.username, u.email, u.is_admin, u.subscription_status, u.catalog_permissions,
		        (SELECT COUNT(*) FROM profiles p WHERE p.user_id = u.id) AS profiles_count,
		        COALESCE(u.failed_login_attempts, 0), u.locked_until, COALESCE(u.must_change_password, FALSE),
		        u.created_at
		 FROM users u
		 WHERE u.id = $1`,
		id,
	).Scan(
		&dto.ID, &dto.Name, &dto.Username, &dto.Email, &dto.IsAdmin, &dto.SubscriptionStatus, &permsRaw,
		&dto.ProfilesCount, &dto.FailedLoginAttempts, &lockedUntil, &dto.MustChangePassword, &createdAt,
	)
	if err != nil {
		return nil, err
	}
	dto.CatalogPermissions = ParseCatalogPermissions(permsRaw)
	if lockedUntil != nil && time.Now().Before(*lockedUntil) {
		s := lockedUntil.UTC().Format(time.RFC3339)
		dto.LockedUntil = &s
		dto.IsLocked = true
	}
	if createdAt != nil {
		s := createdAt.UTC().Format(time.RFC3339)
		dto.CreatedAt = &s
	}
	return &dto, nil
}

// AdminListUsers handles GET /api/admin/users
func (a *API) AdminListUsers(w http.ResponseWriter, r *http.Request) {
	search := strings.TrimSpace(r.URL.Query().Get("search"))

	rows, err := a.db.Query(r.Context(),
		`SELECT u.id::text, u.name, u.username, u.email, u.is_admin, u.subscription_status, u.catalog_permissions,
		        (SELECT COUNT(*) FROM profiles p WHERE p.user_id = u.id) AS profiles_count,
		        COALESCE(u.failed_login_attempts, 0), u.locked_until, COALESCE(u.must_change_password, FALSE),
		        u.created_at
		 FROM users u
		 ORDER BY u.is_admin DESC, u.name ASC`,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudieron cargar los usuarios."})
		return
	}
	defer rows.Close()

	allUsers := []adminUserDTO{}
	filtered := []adminUserDTO{}
	searchLower := strings.ToLower(search)

	var activeCount, suspendedCount, adminCount, adultEnabledCount, lockedCount int
	now := time.Now()

	for rows.Next() {
		var dto adminUserDTO
		var permsRaw []byte
		var createdAt, lockedUntil *time.Time
		if err := rows.Scan(
			&dto.ID, &dto.Name, &dto.Username, &dto.Email, &dto.IsAdmin, &dto.SubscriptionStatus, &permsRaw,
			&dto.ProfilesCount, &dto.FailedLoginAttempts, &lockedUntil, &dto.MustChangePassword, &createdAt,
		); err != nil {
			continue
		}
		dto.CatalogPermissions = ParseCatalogPermissions(permsRaw)
		if lockedUntil != nil && now.Before(*lockedUntil) {
			s := lockedUntil.UTC().Format(time.RFC3339)
			dto.LockedUntil = &s
			dto.IsLocked = true
			lockedCount++
		}
		if createdAt != nil {
			s := createdAt.UTC().Format(time.RFC3339)
			dto.CreatedAt = &s
		}

		allUsers = append(allUsers, dto)
		if dto.SubscriptionStatus == "active" {
			activeCount++
		} else {
			suspendedCount++
		}
		if dto.IsAdmin {
			adminCount++
		}
		if dto.CatalogPermissions.Adult {
			adultEnabledCount++
		}

		emailMatch := dto.Email != nil && strings.Contains(strings.ToLower(*dto.Email), searchLower)
		if searchLower == "" ||
			strings.Contains(strings.ToLower(dto.Name), searchLower) ||
			strings.Contains(strings.ToLower(dto.Username), searchLower) ||
			emailMatch {
			filtered = append(filtered, dto)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"summary": map[string]int{
			"total":         len(allUsers),
			"active":        activeCount,
			"suspended":     suspendedCount,
			"admins":        adminCount,
			"adult_enabled": adultEnabledCount,
			"locked":        lockedCount,
		},
		"data": filtered,
	})
}

// AdminCreateUser handles POST /api/admin/users
func (a *API) AdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name               string                   `json:"name"`
		Username           string                   `json:"username"`
		Email              string                   `json:"email"`
		Password           string                   `json:"password"`
		IsAdmin            bool                     `json:"is_admin"`
		SubscriptionStatus string                   `json:"subscription_status"`
		CatalogPermissions *CatalogPermissionsInput `json:"catalog_permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "JSON inválido."})
		return
	}

	name := strings.TrimSpace(body.Name)
	username := NormalizeUsername(body.Username)
	if name == "" || len(name) > 120 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El nombre es obligatorio (máx. 120 caracteres)."})
		return
	}
	if !IsValidUsername(username) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El nombre de usuario debe tener entre 3 y 40 caracteres (solo letras, números, punto, guion o guion bajo, sin espacios)."})
		return
	}
	if len(body.Password) < 8 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La contraseña debe tener al menos 8 caracteres."})
		return
	}

	var emailPtr *string
	if trimmedEmail := strings.ToLower(strings.TrimSpace(body.Email)); trimmedEmail != "" {
		if !strings.Contains(trimmedEmail, "@") || len(trimmedEmail) > 255 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El correo opcional no es válido."})
			return
		}
		emailPtr = &trimmedEmail
	}

	subStatus := strings.TrimSpace(body.SubscriptionStatus)
	if subStatus == "" {
		subStatus = "active"
	}
	if subStatus != "active" && subStatus != "suspended" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Estado de suscripción inválido (active o suspended)."})
		return
	}

	perms := NormalizeCatalogPermissions(body.CatalogPermissions, DefaultCatalogPermissions())
	permsJSON, _ := json.Marshal(perms)

	passHash, err := auth.HashBcrypt(body.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo cifrar la contraseña."})
		return
	}

	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Error de base de datos."})
		return
	}
	defer tx.Rollback(r.Context())

	var newID string
	err = tx.QueryRow(r.Context(),
		`INSERT INTO users (id, name, username, email, password, subscription_status, is_admin, catalog_permissions, settings, created_at, updated_at)
		 VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6, $7::jsonb, '{"theme":"dark","max_concurrent_streams":4}'::jsonb, NOW(), NOW())
		 RETURNING id::text`,
		name, username, emailPtr, passHash, subStatus, body.IsAdmin, string(permsJSON),
	).Scan(&newID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Ese nombre de usuario o correo ya está registrado."})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo crear el usuario."})
		return
	}

	avatar := "https://api.dicebear.com/7.x/bottts/svg?seed=" + url.QueryEscape(username) + "&backgroundColor=0f172a"
	_, err = tx.Exec(r.Context(),
		`INSERT INTO profiles (id, user_id, name, avatar_url, is_kids, pin, preferences, created_at, updated_at)
		 VALUES (gen_random_uuid(), $1, 'Principal', $2, FALSE, NULL, '{"audio_language":"es","subtitle_language":"es","autoplay_next_episode":true}'::jsonb, NOW(), NOW())`,
		newID, avatar,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo crear el perfil inicial del usuario."})
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Error al confirmar creación de usuario."})
		return
	}

	dto, err := a.fetchAdminUserByID(r.Context(), newID)
	if err != nil {
		writeJSON(w, http.StatusCreated, map[string]any{
			"status":  "success",
			"message": "Usuario creado correctamente.",
		})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"status":  "success",
		"message": "Usuario creado correctamente.",
		"data":    dto,
	})
}

// AdminUpdateUser handles PUT /api/admin/users/{id}
func (a *API) AdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	targetID := chi.URLParam(r, "id")

	existing, err := a.loadUserAccess(r.Context(), targetID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "ID de usuario inválido."})
		return
	}

	var body struct {
		Name               *string                  `json:"name"`
		Username           *string                  `json:"username"`
		Email              *string                  `json:"email"`
		Password           *string                  `json:"password"`
		IsAdmin            *bool                    `json:"is_admin"`
		SubscriptionStatus *string                  `json:"subscription_status"`
		CatalogPermissions *CatalogPermissionsInput `json:"catalog_permissions"`
		UnlockAccount      *bool                    `json:"unlock_account"`
		MustChangePassword *bool                    `json:"must_change_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "JSON inválido."})
		return
	}

	name := existing.Name
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
	}
	username := existing.Username
	if body.Username != nil {
		username = NormalizeUsername(*body.Username)
	}
	if name == "" || len(name) > 120 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El nombre es obligatorio (máx. 120 caracteres)."})
		return
	}
	if !IsValidUsername(username) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Nombre de usuario inválido (3-40 caracteres, sin espacios)."})
		return
	}

	emailPtr := existing.Email
	if body.Email != nil {
		trimmed := strings.ToLower(strings.TrimSpace(*body.Email))
		if trimmed == "" {
			emailPtr = nil
		} else {
			if !strings.Contains(trimmed, "@") || len(trimmed) > 255 {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "El correo opcional no es válido."})
				return
			}
			emailPtr = &trimmed
		}
	}

	targetIsAdmin := existing.IsAdmin
	if body.IsAdmin != nil {
		targetIsAdmin = *body.IsAdmin
	}

	targetStatus := existing.SubscriptionStatus
	if body.SubscriptionStatus != nil && strings.TrimSpace(*body.SubscriptionStatus) != "" {
		targetStatus = strings.TrimSpace(*body.SubscriptionStatus)
	}
	if targetStatus != "active" && targetStatus != "suspended" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Estado de suscripción inválido."})
		return
	}

	if claims.UserID == existing.ID {
		if !targetIsAdmin {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "No puedes quitarte el rol de administrador a tu propia cuenta."})
			return
		}
		if targetStatus != "active" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "No puedes suspender tu propia cuenta de administrador."})
			return
		}
	}

	if existing.IsAdmin && !targetIsAdmin {
		var adminCount int
		_ = a.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM users WHERE is_admin = TRUE`).Scan(&adminCount)
		if adminCount <= 1 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Debe existir al menos un usuario administrador en el sistema."})
			return
		}
	}

	perms := NormalizeCatalogPermissions(body.CatalogPermissions, existing.Permissions)
	permsJSON, _ := json.Marshal(perms)

	revokeSessions := targetStatus != "active" || targetIsAdmin != existing.IsAdmin || existing.SubscriptionStatus != targetStatus
	unlockNow := body.UnlockAccount != nil && *body.UnlockAccount
	mustChange := existing.MustChangePassword
	if body.MustChangePassword != nil {
		mustChange = *body.MustChangePassword
	}

	if body.Password != nil && strings.TrimSpace(*body.Password) != "" {
		if len(*body.Password) < 8 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La nueva contraseña debe tener al menos 8 caracteres."})
			return
		}
		passHash, err := auth.HashBcrypt(*body.Password)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo cifrar la contraseña."})
			return
		}
		// Changing password always revokes existing sessions and clears temporary lockouts.
		if body.MustChangePassword == nil {
			mustChange = false
		}
		_, err = a.db.Exec(r.Context(),
			`UPDATE users
			 SET name = $1, username = $2, email = $3, password = $4, is_admin = $5, subscription_status = $6,
			     catalog_permissions = $7::jsonb, session_version = COALESCE(session_version, 1) + 1,
			     failed_login_attempts = 0, locked_until = NULL, last_failed_login_at = NULL,
			     must_change_password = $8, updated_at = NOW()
			 WHERE id = $9`,
			name, username, emailPtr, passHash, targetIsAdmin, targetStatus, string(permsJSON), mustChange, targetID,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Ese nombre de usuario o correo ya está en uso."})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo actualizar el usuario."})
			return
		}
	} else {
		svBump := 0
		if revokeSessions {
			svBump = 1
		}
		if unlockNow {
			_, err = a.db.Exec(r.Context(),
				`UPDATE users
				 SET name = $1, username = $2, email = $3, is_admin = $4, subscription_status = $5,
				     catalog_permissions = $6::jsonb, session_version = COALESCE(session_version, 1) + $7,
				     failed_login_attempts = 0, locked_until = NULL, last_failed_login_at = NULL,
				     must_change_password = $8, updated_at = NOW()
				 WHERE id = $9`,
				name, username, emailPtr, targetIsAdmin, targetStatus, string(permsJSON), svBump, mustChange, targetID,
			)
		} else {
			_, err = a.db.Exec(r.Context(),
				`UPDATE users
				 SET name = $1, username = $2, email = $3, is_admin = $4, subscription_status = $5,
				     catalog_permissions = $6::jsonb, session_version = COALESCE(session_version, 1) + $7,
				     must_change_password = $8, updated_at = NOW()
				 WHERE id = $9`,
				name, username, emailPtr, targetIsAdmin, targetStatus, string(permsJSON), svBump, mustChange, targetID,
			)
		}
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Ese nombre de usuario o correo ya está en uso."})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo actualizar el usuario."})
			return
		}
	}

	dto, err := a.fetchAdminUserByID(r.Context(), targetID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Usuario actualizado correctamente."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "success",
		"message": "Usuario actualizado correctamente.",
		"data":    dto,
	})
}

// AdminUnlockUser handles POST /api/admin/users/{id}/unlock
func (a *API) AdminUnlockUser(w http.ResponseWriter, r *http.Request) {
	targetID := chi.URLParam(r, "id")
	tag, err := a.db.Exec(r.Context(),
		`UPDATE users
		 SET failed_login_attempts = 0, locked_until = NULL, last_failed_login_at = NULL, updated_at = NOW()
		 WHERE id = $1`,
		targetID,
	)
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Usuario no encontrado."})
		return
	}
	dto, err := a.fetchAdminUserByID(r.Context(), targetID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Cuenta desbloqueada correctamente."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "success",
		"message": "Cuenta @" + dto.Username + " desbloqueada correctamente.",
		"data":    dto,
	})
}

// AdminDeleteUser handles DELETE /api/admin/users/{id}
func (a *API) AdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	targetID := chi.URLParam(r, "id")

	existing, err := a.loadUserAccess(r.Context(), targetID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "ID de usuario inválido."})
		return
	}

	if claims.UserID == existing.ID {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "No puedes eliminar tu propia cuenta mientras estás conectado."})
		return
	}

	if existing.IsAdmin {
		var adminCount int
		_ = a.db.QueryRow(r.Context(), `SELECT COUNT(*) FROM users WHERE is_admin = TRUE`).Scan(&adminCount)
		if adminCount <= 1 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "No puedes eliminar al único administrador del sistema."})
			return
		}
	}

	if _, err := a.db.Exec(r.Context(), `DELETE FROM users WHERE id = $1`, targetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo eliminar el usuario."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "success",
		"message": "Usuario @" + existing.Username + " eliminado correctamente.",
	})
}
