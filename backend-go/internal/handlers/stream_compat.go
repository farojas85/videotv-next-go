package handlers

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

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
	audioCodec := ""
	if rawTracks, ok := meta["AudioTracks"].([]any); ok && len(rawTracks) > 0 {
		if first, ok := rawTracks[0].(map[string]any); ok {
			if c, ok := first["codec"].(string); ok {
				audioCodec = strings.TrimSpace(c)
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

// buildCompatibleStreamURL generates a signed, short-lived stream endpoint URL for <video> and TV players.
func (a *API) buildCompatibleStreamURL(itemID, r2Key string, decision transcode.PlaybackDecision) string {
	mode := decision.Mode
	videoCopy := decision.VideoCopy
	audioCopy := decision.AudioCopy
	if mode != "remux" && mode != "transcode" {
		// Fallback URL always uses universal transcode if direct play fails on the client
		mode = "transcode"
		videoCopy = false
		audioCopy = false
	}

	tok := transcode.SignStreamToken(a.cfg.JWTSecret, transcode.StreamTokenPayload{
		ItemID:    itemID,
		R2Key:     r2Key,
		Mode:      mode,
		VideoCopy: videoCopy,
		AudioCopy: audioCopy,
		Exp:       time.Now().Add(4 * time.Hour).Unix(),
	})

	return "/api/stream/" + url.PathEscape(itemID) + "/transcode?st=" + url.QueryEscape(tok)
}

// TranscodeStream handles GET /api/stream/{itemId}/transcode?st=<signed-token>&start=<seconds>
// Streams live fragmented MP4 directly from R2 via FFmpeg with zero temp disk usage.
func (a *API) TranscodeStream(w http.ResponseWriter, r *http.Request) {
	if a.streamer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "Transcoder not initialized."})
		return
	}

	itemID := chi.URLParam(r, "itemId")
	token := strings.TrimSpace(r.URL.Query().Get("st"))
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Missing stream token."})
		return
	}

	payload, err := transcode.VerifyStreamToken(a.cfg.JWTSecret, token)
	if err != nil || payload.ItemID != itemID || strings.TrimSpace(payload.R2Key) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Invalid or expired stream token."})
		return
	}

	var startSeconds float64
	if rawStart := strings.TrimSpace(r.URL.Query().Get("start")); rawStart != "" {
		if parsed, parseErr := strconv.ParseFloat(rawStart, 64); parseErr == nil && parsed > 0 {
			startSeconds = parsed
		}
	}

	sourceURL, err := a.r2.PresignGet(r.Context(), payload.R2Key, 4*time.Hour)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Failed to sign R2 source URL."})
		return
	}

	// Allow optional force=transcode query param in case remux fails on a specific client
	mode := payload.Mode
	videoCopy := payload.VideoCopy
	audioCopy := payload.AudioCopy
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "transcode") {
		mode = "transcode"
		videoCopy = false
		audioCopy = false
	}

	if err := a.streamer.Stream(r.Context(), w, sourceURL, startSeconds, mode, videoCopy, audioCopy); err != nil {
		if errors.Is(err, transcode.ErrBusy) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": "Transcode stream failed."})
	}
}
