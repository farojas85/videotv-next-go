package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"videotv-backend/internal/auth"
)

const (
	userAccessKey ctxKey = "user_access"

	maxAccountLoginFailures = 5
	knownSeededAdminPass    = "admin123456"
)

func getUserAccess(ctx context.Context) (userAccess, bool) {
	u, ok := ctx.Value(userAccessKey).(userAccess)
	return u, ok
}

func validateHTTPURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return (scheme == "https" || scheme == "http") && parsed.Host != ""
}

// computeAccountLockoutDuration returns a progressive lockout duration once failedAttempts reaches the threshold.
func computeAccountLockoutDuration(failedAttempts int) time.Duration {
	switch {
	case failedAttempts >= 15:
		return 60 * time.Minute
	case failedAttempts >= 10:
		return 30 * time.Minute
	case failedAttempts >= maxAccountLoginFailures:
		return 15 * time.Minute
	default:
		return 0
	}
}

func formatRetryMinutes(d time.Duration) string {
	if d <= time.Minute {
		secs := int(math.Ceil(d.Seconds()))
		if secs < 1 {
			secs = 1
		}
		return fmt.Sprintf("%d segundo(s)", secs)
	}
	mins := int(math.Ceil(d.Minutes()))
	return fmt.Sprintf("%d minuto(s)", mins)
}

func writeTooManyRequests(w http.ResponseWriter, msg string, retryAfter time.Duration) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"status":              "error",
		"locked":              true,
		"retry_after_seconds": secs,
		"message":             msg,
	})
}

// verifyProfilePinWithLockout enforces per-(user, profile) rate limiting and progressive lockout
// on every endpoint that checks a 4-digit profile PIN.
func (a *API) verifyProfilePinWithLockout(userID, profileID, providedPin string, pinHash *string) (status int, msg string, retryAfter time.Duration) {
	if pinHash == nil || *pinHash == "" {
		return http.StatusOK, "", 0
	}
	key := userID + ":" + profileID
	if a.pinLockout != nil {
		if locked, rem := a.pinLockout.Check(key); locked {
			return http.StatusTooManyRequests,
				fmt.Sprintf("PIN bloqueado temporalmente por demasiados intentos fallidos. Intenta nuevamente en %s.", formatRetryMinutes(rem)),
				rem
		}
	}
	if a.pinLimiter != nil && !a.pinLimiter.Allow(key) {
		return http.StatusTooManyRequests, "Demasiados intentos de PIN. Espera unos segundos.", 12 * time.Second
	}

	if providedPin == "" || !auth.VerifyBcrypt(providedPin, *pinHash) {
		if a.pinLockout != nil {
			if locked, rem, _ := a.pinLockout.RecordFailure(key); locked {
				return http.StatusTooManyRequests,
					fmt.Sprintf("Demasiados intentos incorrectos de PIN. Bloqueado por %s.", formatRetryMinutes(rem)),
					rem
			}
		}
		return http.StatusForbidden, "PIN incorrecto.", 0
	}

	if a.pinLockout != nil {
		a.pinLockout.Reset(key)
	}
	return http.StatusOK, "", 0
}

// SelectProfile handles POST /api/profiles/{id}/select
// Issues a server-signed JWT bound to the selected profile (enforcing PIN checks both when
// exiting a PIN-protected Kids profile and when entering a PIN-protected target profile).
func (a *API) SelectProfile(w http.ResponseWriter, r *http.Request) {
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

	targetID := chi.URLParam(r, "id")
	var body struct {
		Pin      string `json:"pin"`
		ExitPin  string `json:"exit_pin"`
		Client   string `json:"client"`
		Remember bool   `json:"remember"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	allProfiles, err := a.fetchAllUserProfileRows(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudieron cargar los perfiles."})
		return
	}
	targetRow, allowed, denyCode, denyMsg := evaluateProfileAccess(allProfiles, targetID, access.MaxProfiles, access.AllowKidsProfile)
	if !allowed {
		if denyCode == "profile_not_found" {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Perfil no encontrado."})
			return
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "code": denyCode, "message": denyMsg})
		return
	}

	target := resolvedProfile{
		ID:        targetRow.ID,
		Name:      targetRow.Name,
		AvatarURL: targetRow.AvatarURL,
		IsKids:    targetRow.IsKids,
		HasPin:    targetRow.HasPin,
	}
	var targetPinHash *string
	err = a.db.QueryRow(r.Context(),
		`SELECT pin FROM profiles WHERE id = $1 AND user_id = $2`,
		targetID, claims.UserID,
	).Scan(&targetPinHash)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Perfil no encontrado."})
		return
	}

	// If currently locked inside a Kids profile and switching away from it, require the Kids profile's PIN (if set).
	if claims.ProfileID != "" && claims.IsKids && claims.ProfileID != target.ID {
		var curPinHash *string
		_ = a.db.QueryRow(r.Context(),
			`SELECT pin FROM profiles WHERE id = $1 AND user_id = $2`,
			claims.ProfileID, claims.UserID,
		).Scan(&curPinHash)
		if curPinHash != nil && *curPinHash != "" {
			exitCode := body.ExitPin
			if exitCode == "" {
				exitCode = body.Pin
			}
			status, msg, rem := a.verifyProfilePinWithLockout(claims.UserID, claims.ProfileID, exitCode, curPinHash)
			if status != http.StatusOK {
				if status == http.StatusTooManyRequests {
					writeTooManyRequests(w, msg, rem)
					return
				}
				writeJSON(w, status, map[string]string{"status": "error", "message": "Se requiere el PIN del perfil infantil para cambiar de perfil."})
				return
			}
		}
	}

	// If target profile itself has a PIN, require and verify it.
	if targetPinHash != nil && *targetPinHash != "" {
		status, msg, rem := a.verifyProfilePinWithLockout(claims.UserID, target.ID, body.Pin, targetPinHash)
		if status != http.StatusOK {
			if status == http.StatusTooManyRequests {
				writeTooManyRequests(w, msg, rem)
				return
			}
			writeJSON(w, status, map[string]string{"status": "error", "message": msg})
			return
		}
	}

	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, err := auth.SignTokenWithOptions(a.cfg.JWTSecret, auth.TokenOptions{
		UserID:         access.ID,
		Username:       access.Username,
		IsAdmin:        access.IsAdmin,
		SessionVersion: access.SessionVersion,
		ProfileID:      target.ID,
		IsKids:         target.IsKids,
	}, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo emitir la sesión del perfil."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"token":      tok,
		"expires_in": int(ttl.Seconds()),
		"profile": map[string]any{
			"id":          target.ID,
			"name":        target.Name,
			"avatar_url":  target.AvatarURL,
			"is_kids":     target.IsKids,
			"has_pin":     target.HasPin,
			"preferences": preferencesToMap(targetRow.Preferences),
		},
	})
}

// ChangePassword handles POST /api/auth/change-password
// Rotates the authenticated user's password, increments session_version (revoking all previous tokens),
// clears must_change_password, and returns a fresh JWT.
func (a *API) ChangePassword(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	if claims.IsKids {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "No puedes cambiar la contraseña desde un perfil infantil."})
		return
	}

	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
		Client          string `json:"client"`
		Remember        bool   `json:"remember"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "JSON inválido."})
		return
	}
	if body.CurrentPassword == "" || len(body.NewPassword) < 8 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La nueva contraseña debe tener al menos 8 caracteres."})
		return
	}
	if body.NewPassword == body.CurrentPassword {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La nueva contraseña debe ser diferente a la actual."})
		return
	}
	if body.NewPassword == knownSeededAdminPass {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "No puedes usar la contraseña por defecto del sistema."})
		return
	}

	var passHash string
	err := a.db.QueryRow(r.Context(), `SELECT password FROM users WHERE id = $1`, claims.UserID).Scan(&passHash)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
		return
	}
	if !auth.VerifyBcrypt(body.CurrentPassword, passHash) {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "La contraseña actual es incorrecta."})
		return
	}

	newHash, err := auth.HashBcrypt(body.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo cifrar la contraseña."})
		return
	}

	var newSV int
	err = a.db.QueryRow(r.Context(),
		`UPDATE users
		 SET password = $1, session_version = COALESCE(session_version, 1) + 1,
		     must_change_password = FALSE, failed_login_attempts = 0, locked_until = NULL,
		     last_failed_login_at = NULL, updated_at = NOW()
		 WHERE id = $2
		 RETURNING session_version`,
		newHash, claims.UserID,
	).Scan(&newSV)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo actualizar la contraseña."})
		return
	}

	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, err := auth.SignTokenWithOptions(a.cfg.JWTSecret, auth.TokenOptions{
		UserID:         claims.UserID,
		Username:       claims.Username,
		IsAdmin:        claims.IsAdmin,
		SessionVersion: newSV,
		ProfileID:      claims.ProfileID,
		IsKids:         claims.IsKids,
	}, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Contraseña cambiada, pero no se pudo renovar la sesión."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"message":    "Contraseña actualizada correctamente. Las sesiones anteriores fueron cerradas.",
		"token":      tok,
		"expires_in": int(ttl.Seconds()),
	})
}

// LogoutAll handles POST /api/auth/logout-all
// Increments session_version so all issued tokens for this user are revoked immediately.
func (a *API) LogoutAll(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	if claims.IsKids {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Sal del perfil infantil antes de cerrar todas las sesiones."})
		return
	}
	_, err := a.db.Exec(r.Context(),
		`UPDATE users SET session_version = COALESCE(session_version, 1) + 1, updated_at = NOW() WHERE id = $1`,
		claims.UserID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudieron revocar las sesiones."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "success",
		"message": "Todas las sesiones han sido cerradas.",
	})
}
