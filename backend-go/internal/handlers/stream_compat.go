package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"videotv-backend/internal/r2"
	"videotv-backend/internal/transcode"
)

func parseOptionalBoolQuery(r *http.Request, key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(r.URL.Query().Get(key)))
	switch raw {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	default:
		return fallback
	}
}

func parseClientProfileFromRequest(r *http.Request) transcode.ClientProfile {
	prof := transcode.DefaultClientProfile(r.URL.Query().Get("client"))
	prof.SupportsHEVC = parseOptionalBoolQuery(r, "supports_hevc", prof.SupportsHEVC)
	prof.SupportsMKV = parseOptionalBoolQuery(r, "supports_mkv", prof.SupportsMKV)
	prof.SupportsAC3 = parseOptionalBoolQuery(r, "supports_ac3", prof.SupportsAC3)
	prof.SupportsDTS = parseOptionalBoolQuery(r, "supports_dts", prof.SupportsDTS)
	prof.SupportsAV1 = parseOptionalBoolQuery(r, "supports_av1", prof.SupportsAV1)
	prof.SupportsVP9 = parseOptionalBoolQuery(r, "supports_vp9", prof.SupportsVP9)
	return prof
}

func extractMediaProfileFromMetadata(meta map[string]any, r2Key string) transcode.MediaProfile {
	return extractMediaProfileWithAudio(meta, r2Key, "")
}

func extractMediaProfileWithAudio(meta map[string]any, r2Key, selectedAudioCodec string) transcode.MediaProfile {
	audioCodec := strings.TrimSpace(selectedAudioCodec)
	if audioCodec == "" {
		if rawTracks, ok := meta["AudioTracks"].([]any); ok && len(rawTracks) > 0 {
			if first, ok := rawTracks[0].(map[string]any); ok {
				if c, ok := first["codec"].(string); ok {
					audioCodec = strings.TrimSpace(c)
				}
			}
		}
	}
	return transcode.MediaProfile{
		Container:       transcode.ContainerFromKey(r2Key),
		VideoCodec:      metadataString(meta, "VideoCodec"),
		AudioCodec:      audioCodec,
		Resolution:      metadataString(meta, "Resolution"),
		DurationSeconds: metadataInt(meta, "DurationSeconds"),
	}
}

// applyWebMultiAudioDecision promotes Web Direct Play to a low-CPU FFmpeg remux when
// the selected audio track is not the container's first audio track (track_order > 0),
// because standard web browsers (Chrome/Edge/Firefox) do not expose multi-audio switching
// on HTML5 <video> Direct Play and would otherwise always play Track 0 (e.g. English).
// Native TV/mobile clients (androidtv, android, firetv, appletv, tizen, webos, roku)
// keep Direct Play (0% VPS CPU) and switch embedded tracks natively via media_kit/ExoPlayer/AVPlayer.
func applyWebMultiAudioDecision(decision transcode.PlaybackDecision, media transcode.MediaProfile, client transcode.ClientProfile, audioSel AudioSelectionResult) transcode.PlaybackDecision {
	if client.Client != "web" || decision.Mode != "direct" || audioSel.Selected == nil || !audioSel.HasMultiple {
		return decision
	}
	if audioSel.Selected.TrackOrder <= 0 {
		return decision
	}

	vc := strings.ToLower(strings.TrimSpace(media.VideoCodec))
	ac := strings.ToLower(strings.TrimSpace(audioSel.Selected.Codec))
	canCopyVideo := vc == "" || vc == "h264" || vc == "avc" || vc == "avc1"
	canCopyAudio := ac == "aac" || ac == "mp3"

	if canCopyVideo {
		return transcode.PlaybackDecision{
			Mode:          "remux",
			CanDirectPlay: false,
			VideoCopy:     true,
			AudioCopy:     canCopyAudio,
			Reason:        "Remux rápido a MP4 con la pista de audio seleccionada (" + audioSel.Selected.DisplayTitle + ").",
		}
	}
	return transcode.PlaybackDecision{
		Mode:          "transcode",
		CanDirectPlay: false,
		VideoCopy:     false,
		AudioCopy:     false,
		Reason:        "Transcodificación compatible con la pista de audio seleccionada (" + audioSel.Selected.DisplayTitle + ").",
	}
}

func (a *API) streamTokenTTL() time.Duration {
	mins := a.cfg.StreamURLTTLMinutes
	if mins <= 0 {
		mins = 60
	}
	return time.Duration(mins) * time.Minute
}

type streamTokenContext struct {
	ItemID              string
	UserID              string
	SessionVersion      int
	ProfileID           string
	IsKids              bool
	R2Key               string
	AudioTrackOrder     int
	AllowForceTranscode bool
}

// buildAbsoluteAPIURL constructs an absolute URL (https://host/path) when request Host is available,
// preserving compatibility with native mobile/TV players (Flutter media_kit/ExoPlayer) that pass
// direct_stream_url straight to the video engine without prepending BASE_URL.
func (a *API) buildAbsoluteAPIURL(r *http.Request, relPath string) string {
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return relPath
	}
	scheme := "http"
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = strings.ToLower(proto)
	} else if r.TLS != nil {
		scheme = "https"
	} else {
		for _, o := range a.cfg.AllowedOrigins {
			if u, err := url.Parse(strings.TrimSpace(o)); err == nil && strings.EqualFold(u.Host, r.Host) && u.Scheme != "" {
				scheme = strings.ToLower(u.Scheme)
				break
			}
		}
	}
	return scheme + "://" + r.Host + relPath
}

// buildDirectStreamURL creates a signed backend redirect URL so raw Cloudflare R2 presigned URLs
// and internal bucket keys are never exposed in /api/stream/{itemId} JSON responses.
func (a *API) buildDirectStreamURL(r *http.Request, sc streamTokenContext) string {
	tok := transcode.SignStreamToken(a.cfg.EffectiveStreamSecret(), transcode.StreamTokenPayload{
		ItemID:         sc.ItemID,
		UserID:         sc.UserID,
		SessionVersion: sc.SessionVersion,
		ProfileID:      sc.ProfileID,
		IsKids:         sc.IsKids,
		R2Key:          sc.R2Key,
		Mode:           "direct",
		Exp:            time.Now().Add(a.streamTokenTTL()).Unix(),
	})
	rel := "/api/stream/" + url.PathEscape(sc.ItemID) + "/direct?st=" + url.QueryEscape(tok)
	return a.buildAbsoluteAPIURL(r, rel)
}

// buildCompatibleStreamURL generates a signed, user-bound, short-lived stream endpoint URL for <video> and TV players.
// When the primary decision is "direct" (e.g. Android TV Direct Play), this fallback URL still embeds the selected
// AudioTrackOrder and uses fast H.264 remux when possible (so audio-switch fallback stays ~2-5% CPU), while
// supporting ?force=transcode for full universal H.264 + AAC transcoding on decode errors.
func (a *API) buildCompatibleStreamURL(sc streamTokenContext, decision transcode.PlaybackDecision, media transcode.MediaProfile) string {
	mode := decision.Mode
	videoCopy := decision.VideoCopy
	audioCopy := decision.AudioCopy
	if mode != "remux" && mode != "transcode" {
		vc := strings.ToLower(strings.TrimSpace(media.VideoCodec))
		ac := strings.ToLower(strings.TrimSpace(media.AudioCodec))
		if vc == "h264" || vc == "avc" || vc == "avc1" {
			mode = "remux"
			videoCopy = true
			audioCopy = ac == "aac" || ac == "mp3"
		} else {
			mode = "transcode"
			videoCopy = false
			audioCopy = false
		}
	}

	tok := transcode.SignStreamToken(a.cfg.EffectiveStreamSecret(), transcode.StreamTokenPayload{
		ItemID:              sc.ItemID,
		UserID:              sc.UserID,
		SessionVersion:      sc.SessionVersion,
		ProfileID:           sc.ProfileID,
		IsKids:              sc.IsKids,
		R2Key:               sc.R2Key,
		Mode:                mode,
		VideoCopy:           videoCopy,
		AudioCopy:           audioCopy,
		AudioTrackOrder:     sc.AudioTrackOrder,
		AllowForceTranscode: sc.AllowForceTranscode,
		Exp:                 time.Now().Add(a.streamTokenTTL()).Unix(),
	})

	return "/api/stream/" + url.PathEscape(sc.ItemID) + "/transcode?st=" + url.QueryEscape(tok)
}

// authorizeLiveStreamToken re-verifies user activity, session revocation, profile Kids lock,
// catalog existence, and item permissions against PostgreSQL so revocations take effect immediately.
func (a *API) authorizeLiveStreamToken(ctx context.Context, payload *transcode.StreamTokenPayload) (resolvedKey string, status int, msg string) {
	if payload == nil || strings.TrimSpace(payload.UserID) == "" || strings.TrimSpace(payload.ItemID) == "" {
		return "", http.StatusUnauthorized, "Invalid stream token."
	}

	access, err := a.loadUserAccess(ctx, payload.UserID)
	if err != nil {
		return "", http.StatusUnauthorized, "Sesión inválida."
	}
	if !access.IsActive() {
		return "", http.StatusForbidden, "Tu cuenta se encuentra suspendida."
	}
	if payload.SessionVersion > 0 && payload.SessionVersion != access.SessionVersion {
		return "", http.StatusUnauthorized, "Sesión revocada. Inicia sesión nuevamente."
	}

	isKids := payload.IsKids
	if payload.ProfileID != "" {
		allProfiles, perr := a.fetchAllUserProfileRows(ctx, payload.UserID)
		if perr != nil {
			return "", http.StatusForbidden, "Perfil inválido."
		}
		profRow, allowed, _, denyMsg := evaluateProfileAccess(allProfiles, payload.ProfileID, access.MaxProfiles, access.AllowKidsProfile)
		if !allowed {
			return "", http.StatusForbidden, denyMsg
		}
		if profRow.IsKids {
			isKids = true
		}
	}

	var mediaType string
	var isAdult bool
	var rating *string
	var metaRaw []byte
	err = a.db.QueryRow(ctx,
		`SELECT type, is_adult, rating, metadata FROM media_catalog WHERE jellyfin_item_id = $1`,
		payload.ItemID,
	).Scan(&mediaType, &isAdult, &rating, &metaRaw)
	if err != nil {
		return "", http.StatusNotFound, "Contenido no disponible."
	}

	if allowed, denyMsg := canProfileAccessMedia(access.Permissions, isKids, isAdult, mediaType, rating); !allowed {
		return "", http.StatusForbidden, denyMsg
	}

	var meta map[string]any
	_ = json.Unmarshal(metaRaw, &meta)
	dbKey := r2.KeyFromMediaPath(metadataString(meta, "Path"))
	if dbKey == "" {
		return "", http.StatusNotFound, "Archivo multimedia no encontrado."
	}
	// Never allow a forged or stale R2Key that does not match the catalog row's current path.
	if payload.R2Key != "" && dbKey != payload.R2Key {
		if optKey := optimizedKeyFor(meta, dbKey); optKey != "" && optKey == payload.R2Key {
			return optKey, http.StatusOK, ""
		}
		return "", http.StatusUnauthorized, "Token de stream desactualizado."
	}

	return dbKey, http.StatusOK, ""
}

// DirectStream handles GET /api/stream/{itemId}/direct?st=<signed-token>
// Re-validates live permissions and redirects (302) straight to a short-lived Cloudflare R2 presigned URL
// so video bytes still bypass the VPS (0% CPU/bandwidth) without exposing raw R2 URLs in API JSON.
func (a *API) DirectStream(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}

	token := strings.TrimSpace(r.URL.Query().Get("st"))
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Missing stream token."})
		return
	}

	payload, err := transcode.VerifyStreamToken(a.cfg.EffectiveStreamSecret(), token)
	if err != nil || payload.ItemID != itemID {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Invalid or expired stream token."})
		return
	}

	r2Key, status, msg := a.authorizeLiveStreamToken(r.Context(), payload)
	if status != http.StatusOK {
		writeJSON(w, status, map[string]string{"status": "error", "message": msg})
		return
	}

	signedURL, err := a.r2.PresignGet(r.Context(), r2Key, a.streamTokenTTL())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Failed to sign R2 stream URL."})
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, signedURL, http.StatusFound)
}

// TranscodeStream handles GET /api/stream/{itemId}/transcode?st=<signed-token>&start=<seconds>
// Streams live fragmented MP4 directly from R2 via FFmpeg with zero temp disk usage,
// enforcing live DB authorization, per-user concurrency caps, and restricted force=transcode.
func (a *API) TranscodeStream(w http.ResponseWriter, r *http.Request) {
	if a.streamer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "Transcoder not initialized."})
		return
	}

	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}

	token := strings.TrimSpace(r.URL.Query().Get("st"))
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Missing stream token."})
		return
	}

	payload, err := transcode.VerifyStreamToken(a.cfg.EffectiveStreamSecret(), token)
	if err != nil || payload.ItemID != itemID {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Invalid or expired stream token."})
		return
	}

	r2Key, status, msg := a.authorizeLiveStreamToken(r.Context(), payload)
	if status != http.StatusOK {
		writeJSON(w, status, map[string]string{"status": "error", "message": msg})
		return
	}

	if a.transcodeLimiter != nil && !a.transcodeLimiter.Allow(payload.UserID) {
		writeTooManyRequests(w, "Demasiadas solicitudes de transcodificación. Intenta nuevamente en unos segundos.", 15*time.Second)
		return
	}

	var startSeconds float64
	if rawStart := strings.TrimSpace(r.URL.Query().Get("start")); rawStart != "" {
		if parsed, parseErr := strconv.ParseFloat(rawStart, 64); parseErr == nil && parsed > 0 {
			startSeconds = parsed
		}
	}

	sourceURL, err := a.r2.PresignGet(r.Context(), r2Key, a.streamTokenTTL())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Failed to sign R2 source URL."})
		return
	}

	// Only allow force=transcode when explicitly permitted by the signed token (e.g. non-direct-play fallback or admin)
	// so regular users cannot force expensive libx264 re-encoding on direct-playable files.
	mode := payload.Mode
	videoCopy := payload.VideoCopy
	audioCopy := payload.AudioCopy
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "transcode") {
		if !payload.AllowForceTranscode {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "La transcodificación forzada no está permitida para este video."})
			return
		}
		mode = "transcode"
		videoCopy = false
		audioCopy = false
	}

	if err := a.streamer.StreamSessionWithAudio(r.Context(), w, payload.UserID, itemID, sourceURL, startSeconds, mode, videoCopy, audioCopy, payload.AudioTrackOrder); err != nil {
		if errors.Is(err, transcode.ErrBusy) || errors.Is(err, transcode.ErrUserBusy) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Transcode stream failed."})
	}
}
