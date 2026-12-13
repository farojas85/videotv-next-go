package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"videotv-backend/internal/auth"
)

// ServerInfo handles GET /api/info (public health & capabilities handshake for mobile/TV apps).
func (a *API) ServerInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "success",
		"app":         "VideoTV",
		"api_version": "1.0",
		"auth_mode":   "username",
		"features": map[string]bool{
			"profiles":             true,
			"kids_mode":            true,
			"adult_catalog":        true,
			"server_search":        true,
			"token_refresh":        true,
			"on_the_fly_transcode":  true,
			"external_subtitles":    true,
			"multi_audio_selection": true,
		},
	})
}

func tokenTTLForClient(client string, remember bool) time.Duration {
	c := strings.ToLower(strings.TrimSpace(client))
	if remember || c == "android" || c == "androidtv" || c == "firetv" || c == "ios" || c == "appletv" || c == "tvos" || c == "flutter" || c == "tizen" || c == "webos" || c == "roku" {
		return 30 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// RefreshToken handles POST /api/auth/refresh
// Re-validates the user in PostgreSQL and issues a fresh JWT so mobile/TV sessions stay alive cleanly.
func (a *API) RefreshToken(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	var body struct {
		Client   string `json:"client"`
		Remember bool   `json:"remember"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Client == "" {
		body.Client = r.URL.Query().Get("client")
	}

	ttl := tokenTTLForClient(body.Client, body.Remember)
	tok, err := auth.SignTokenWithOptions(a.cfg.JWTSecret, auth.TokenOptions{
		UserID:         access.ID,
		Username:       access.Username,
		IsAdmin:        access.IsAdmin,
		SessionVersion: access.SessionVersion,
		ProfileID:      claims.ProfileID,
		IsKids:         claims.IsKids,
	}, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudo renovar la sesión."})
		return
	}

	profiles, _, _ := a.fetchAllowedUserProfiles(r.Context(), access.ID, access.MaxProfiles, access.AllowKidsProfile)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"token":      tok,
		"expires_in": int(ttl.Seconds()),
		"user": map[string]any{
			"id":                  access.ID,
			"name":                access.Name,
			"username":            access.Username,
			"email":               access.Email,
			"subscription_status": access.SubscriptionStatus,
			"is_admin":            access.IsAdmin,
			"max_profiles":        access.MaxProfiles,
			"allow_kids_profile":  access.AllowKidsProfile,
			"catalog_permissions": access.Permissions,
		},
		"profiles": profiles,
	})
}

// UpdateProfile handles PUT /api/profiles/{id}
func (a *API) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	if claims.IsKids {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Debes salir del perfil infantil con PIN antes de editar perfiles."})
		return
	}
	profileID := chi.URLParam(r, "id")

	var body struct {
		Name        *string        `json:"name"`
		IsKids      *bool          `json:"is_kids"`
		AvatarURL   *string        `json:"avatar_url"`
		CurrentPin  string         `json:"current_pin"`
		NewPin      *string        `json:"pin"` // empty string removes PIN; 4 digits sets/changes PIN
		Preferences map[string]any `json:"preferences"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "JSON inválido."})
		return
	}

	access, hasAccess := getUserAccess(r.Context())
	if !hasAccess && a.db != nil {
		var aerr error
		access, aerr = a.loadUserAccess(r.Context(), claims.UserID)
		if aerr != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Usuario no encontrado."})
			return
		}
		hasAccess = true
	}
	if hasAccess && body.IsKids != nil && *body.IsKids && !access.AllowKidsProfile {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"status":  "error",
			"code":    "kids_profile_disabled",
			"message": "Tu cuenta no tiene habilitado el perfil infantil (Kids). Contacta al administrador.",
		})
		return
	}
	if a.db != nil {
		allProfiles, perr := a.fetchAllUserProfileRows(r.Context(), claims.UserID)
		if perr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to verify profile."})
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

	var curName string
	var curAvatar, curPinHash *string
	var curIsKids bool
	var curPrefsRaw []byte
	err := a.db.QueryRow(r.Context(),
		`SELECT name, avatar_url, is_kids, pin, preferences FROM profiles WHERE id = $1 AND user_id = $2`,
		profileID, claims.UserID,
	).Scan(&curName, &curAvatar, &curIsKids, &curPinHash, &curPrefsRaw)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}

	// If profile has a PIN and user wants to modify PIN or disable kids mode, require current_pin with lockout protection
	needsPinCheck := curPinHash != nil && *curPinHash != "" && (body.NewPin != nil || (body.IsKids != nil && curIsKids && !*body.IsKids))
	if needsPinCheck {
		if status, msg, rem := a.verifyProfilePinWithLockout(claims.UserID, profileID, body.CurrentPin, curPinHash); status != http.StatusOK {
			if status == http.StatusTooManyRequests {
				writeTooManyRequests(w, msg, rem)
				return
			}
			writeJSON(w, status, map[string]string{"status": "error", "message": "Current PIN required."})
			return
		}
	}

	if body.Name != nil {
		trimmed := strings.TrimSpace(*body.Name)
		if trimmed == "" || len(trimmed) > 80 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "Invalid profile name."})
			return
		}
		curName = trimmed
	}
	if body.IsKids != nil {
		curIsKids = *body.IsKids
	}
	if body.AvatarURL != nil {
		trimmed := strings.TrimSpace(*body.AvatarURL)
		if trimmed == "" {
			curAvatar = nil
		} else {
			if !validateHTTPURL(trimmed) {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "La URL del avatar debe usar http:// o https://."})
				return
			}
			curAvatar = &trimmed
		}
	}

	nextPinHash := curPinHash
	if body.NewPin != nil {
		p := strings.TrimSpace(*body.NewPin)
		if p == "" {
			nextPinHash = nil
		} else {
			if !pinRegex.MatchString(p) {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"status": "error", "message": "PIN must be 4 digits."})
				return
			}
			h, herr := auth.HashBcrypt(p)
			if herr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "PIN hash error."})
				return
			}
			nextPinHash = &h
		}
	}

	prefs := map[string]any{}
	if len(curPrefsRaw) > 0 {
		_ = json.Unmarshal(curPrefsRaw, &prefs)
	}
	if body.Preferences != nil {
		for k, v := range body.Preferences {
			prefs[k] = v
		}
	}
	prefsJSON, _ := json.Marshal(prefs)

	_, err = a.db.Exec(r.Context(),
		`UPDATE profiles SET name = $1, avatar_url = $2, is_kids = $3, pin = $4, preferences = $5::jsonb, updated_at = NOW()
		 WHERE id = $6 AND user_id = $7`,
		curName, curAvatar, curIsKids, nextPinHash, string(prefsJSON), profileID, claims.UserID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to update profile."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"id":          profileID,
			"name":        curName,
			"avatar_url":  curAvatar,
			"is_kids":     curIsKids,
			"has_pin":     nextPinHash != nil && *nextPinHash != "",
			"preferences": prefs,
		},
	})
}

// DeleteProgress handles DELETE /api/progress/{itemId}
// Removes an item from the active profile's Continue Watching history.
func (a *API) DeleteProgress(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}
	claims := r.Context().Value(claimsKey).(*auth.Claims)
	profileID, _, _, err := a.resolveProfile(r.Context(), claims.UserID, r)
	if err != nil || profileID == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Profile not found."})
		return
	}

	_, err = a.db.Exec(r.Context(),
		`DELETE FROM watch_history WHERE profile_id = $1 AND jellyfin_item_id = $2`,
		profileID, itemID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Failed to delete progress."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Progress removed."})
}

// SearchCatalog handles GET /api/search (and alias GET /api/catalog)
// Server-side search, filtering, sorting, and pagination across the full library,
// strictly enforcing profile Kids filter and user catalog_permissions, with series collapsed.
func (a *API) SearchCatalog(w http.ResponseWriter, r *http.Request) {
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

	_, _, isKids, err := a.resolveProfile(r.Context(), claims.UserID, r)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "No profile found."})
		return
	}

	canViewAdult := access.Permissions.Adult && !isKids
	effectivePerms := CatalogPermissions{
		Movies: access.Permissions.Movies,
		Series: access.Permissions.Series,
		Adult:  canViewAdult,
	}

	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	typeFilter := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("type")))
	genreFilter := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("genre")))
	adultFilter := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("adult"))) // "", "false", "true", "only"
	sortParam := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("sort")))

	page := 1
	if rawPage, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && rawPage > 0 {
		page = rawPage
	}
	limit := 24
	if rawLimit, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && rawLimit > 0 {
		limit = rawLimit
		if limit > 60 {
			limit = 60
		}
	}

	orderSQL := "synced_at DESC"
	switch sortParam {
	case "year":
		orderSQL = "year DESC NULLS LAST, synced_at DESC"
	case "title":
		orderSQL = "title ASC, synced_at DESC"
	case "rating":
		orderSQL = "COALESCE((metadata->>'VoteAverage')::float, 0) DESC, year DESC NULLS LAST, synced_at DESC"
	}

	rows, err := a.db.Query(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog
		 ORDER BY `+orderSQL+` LIMIT 2000`,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "Catalog search failed."})
		return
	}
	defer rows.Close()

	rawItems := []MediaItem{}
	for rows.Next() {
		var it MediaItem
		var gRaw, mRaw []byte
		if scanErr := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); scanErr != nil {
			continue
		}
		if ok, _ := canProfileAccessMedia(effectivePerms, isKids, it.IsAdult, it.Type, it.Rating); !ok {
			continue
		}
		_ = json.Unmarshal(gRaw, &it.Genres)
		_ = json.Unmarshal(mRaw, &it.Metadata)
		rawItems = append(rawItems, it)
	}

	// Collapse series before filtering/paginating so counts & episodes_count are accurate
	collapsed := collapseSeriesCatalog(rawItems)

	genreSet := map[string]string{}
	filtered := make([]MediaItem, 0, len(collapsed))
	for _, it := range collapsed {
		for _, g := range it.Genres {
			gl := strings.ToLower(strings.TrimSpace(g))
			if gl != "" {
				if _, exists := genreSet[gl]; !exists {
					genreSet[gl] = strings.TrimSpace(g)
				}
			}
		}

		// Adult filter
		switch adultFilter {
		case "only":
			if !it.IsAdult {
				continue
			}
		case "true", "all", "1":
			// include both standard and adult (already gated by effectivePerms)
		default:
			// default: exclude adult unless explicitly requested
			if it.IsAdult {
				continue
			}
		}

		// Type filter
		switch typeFilter {
		case "movie", "movies":
			if !strings.EqualFold(it.Type, "Movie") {
				continue
			}
		case "series", "show", "shows":
			if !strings.EqualFold(it.Type, "Series") {
				continue
			}
		}

		// Genre filter
		if genreFilter != "" {
			matchedGenre := false
			for _, g := range it.Genres {
				if strings.EqualFold(strings.TrimSpace(g), genreFilter) {
					matchedGenre = true
					break
				}
			}
			if !matchedGenre {
				continue
			}
		}

		// Text query filter (title, overview, genres)
		if q != "" {
			matched := strings.Contains(strings.ToLower(it.Title), q)
			if !matched && it.Overview != nil {
				matched = strings.Contains(strings.ToLower(*it.Overview), q)
			}
			if !matched {
				for _, g := range it.Genres {
					if strings.Contains(strings.ToLower(g), q) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}

		filtered = append(filtered, it)
	}

	total := len(filtered)
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}

	pageItems := make([]MediaItem, end-start)
	copy(pageItems, filtered[start:end])

	// Hydrate presigned image URLs only for the returned page slice
	for i := range pageItems {
		if pageItems[i].PrimaryImageURL == nil || strings.TrimSpace(*pageItems[i].PrimaryImageURL) == "" {
			var mRaw []byte
			if qerr := a.db.QueryRow(r.Context(), `SELECT metadata FROM media_catalog WHERE jellyfin_item_id = $1`, pageItems[i].JellyfinItemID).Scan(&mRaw); qerr == nil {
				_ = json.Unmarshal(mRaw, &pageItems[i].Metadata)
				a.resolveItemImages(r.Context(), &pageItems[i])
				pageItems[i].Metadata = nil
			}
		}
	}

	availableGenres := make([]string, 0, len(genreSet))
	for _, g := range genreSet {
		availableGenres = append(availableGenres, g)
	}
	sort.Strings(availableGenres)

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"items":            pageItems,
			"total":            total,
			"page":             page,
			"limit":            limit,
			"has_more":         end < total,
			"available_genres": availableGenres,
		},
	})
}

type ExternalSubtitleDTO struct {
	Key      string `json:"-"`
	Language string `json:"language"`
	Format   string `json:"format"`
	URL      string `json:"url"`
}

func (a *API) resolveExternalSubtitles(ctx context.Context, meta map[string]any) []ExternalSubtitleDTO {
	if meta == nil || a.r2 == nil {
		return nil
	}
	raw, ok := meta["SubtitlesVTT"].([]any) // WebVTT produced by the background optimizer
	if !ok || len(raw) == 0 {
		raw, ok = meta["ExternalSubtitles"].([]any)
	}
	if !ok || len(raw) == 0 {
		return nil
	}
	ttl := time.Duration(a.cfg.StreamURLTTLMinutes) * time.Minute
	if ttl <= 0 {
		ttl = 60 * time.Minute
	}
	out := make([]ExternalSubtitleDTO, 0, len(raw))
	for _, entry := range raw {
		key, ok := entry.(string)
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		signed, err := a.r2.PresignGet(ctx, key, ttl)
		if err != nil || signed == "" {
			continue
		}
		ext := strings.TrimPrefix(strings.ToLower(path.Ext(key)), ".")
		lang := inferSubtitleLanguage(key)
		out = append(out, ExternalSubtitleDTO{
			Key:      key,
			Language: lang,
			Format:   ext,
			URL:      signed,
		})
	}
	return out
}

func inferSubtitleLanguage(key string) string {
	base := strings.TrimSuffix(path.Base(key), path.Ext(key))
	parts := strings.Split(base, ".")
	if len(parts) >= 2 {
		candidate := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
		if len(candidate) >= 2 && len(candidate) <= 5 {
			return candidate
		}
	}
	return "und"
}
