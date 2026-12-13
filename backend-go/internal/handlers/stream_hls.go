package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"videotv-backend/internal/r2"
	"videotv-backend/internal/transcode"
)

// StartBackground launches the HLS session reaper and the upload optimizer workers.
func (a *API) StartBackground(ctx context.Context) {
	if a.hls != nil {
		go a.hls.Run(ctx)
	}
	if a.optimizer != nil {
		go a.optimizer.Run(ctx)
	}
}

func newOptimizerFor(a *API) *transcode.Optimizer {
	if !a.cfg.OptimizeOnUpload || a.r2 == nil {
		return nil
	}
	o := transcode.NewOptimizer(a.cfg.FFmpegPath, a.cfg.OptimizeWorkDir, a.cfg.OptimizeConcurrency, 2, a.r2)
	o.OnDone = a.persistOptimizeResult
	return o
}

func (a *API) persistOptimizeResult(ctx context.Context, res transcode.OptimizeResult) error {
	if a.db == nil {
		return nil
	}
	patch := map[string]any{
		"OptimizedKey":       res.OptimizedKey,
		"OptimizedSourceKey": res.SourceKey,
		"OptimizedVideoCopy": res.VideoCopied,
		"OptimizedAt":        time.Now().UTC().Format(time.RFC3339),
	}
	if len(res.VTTKeys) > 0 {
		patch["SubtitlesVTT"] = res.VTTKeys
	}
	raw, _ := json.Marshal(patch)
	_, err := a.db.Exec(ctx,
		`UPDATE media_catalog SET metadata = COALESCE(metadata, '{}'::jsonb) || $2::jsonb, updated_at = NOW() WHERE jellyfin_item_id = $1`,
		res.ItemID, string(raw))
	if err == nil {
		a.invalidateCatalogCache()
	}
	return err
}

// enqueueOptimize schedules the background H.264/AAC/faststart + VTT job for a freshly indexed item.
func (a *API) enqueueOptimize(ctx context.Context, itemID string) {
	if a.optimizer == nil || a.db == nil || itemID == "" {
		return
	}
	var metaRaw []byte
	if err := a.db.QueryRow(ctx, `SELECT metadata FROM media_catalog WHERE jellyfin_item_id = $1`, itemID).Scan(&metaRaw); err != nil {
		return
	}
	var meta map[string]any
	_ = json.Unmarshal(metaRaw, &meta)
	key := r2.KeyFromMediaPath(metadataString(meta, "Path"))
	if key == "" {
		return
	}
	if metadataString(meta, "OptimizedSourceKey") == key && metadataString(meta, "OptimizedKey") != "" {
		return // already optimized
	}
	job := transcode.OptimizeJob{ItemID: itemID, SourceKey: key, VideoCodec: metadataString(meta, "VideoCodec")}
	if subs, ok := meta["ExternalSubtitles"].([]any); ok {
		for _, s := range subs {
			if k, ok := s.(string); ok && strings.TrimSpace(k) != "" {
				job.ExternalSubtitles = append(job.ExternalSubtitles, k)
			}
		}
	}
	if tracks, ok := meta["SubtitleTracks"].([]any); ok {
		for i, t := range tracks {
			m, _ := t.(map[string]any)
			job.EmbeddedSubtitles = append(job.EmbeddedSubtitles, transcode.EmbeddedSubtitle{
				Index:    i,
				Language: metadataString(m, "language"),
				Codec:    metadataString(m, "codec"),
			})
		}
	}
	if a.optimizer.Enqueue(job) {
		log.Printf("optimizer: queued %s (%s)", itemID, key)
	}
}

// parseCodecListQuery parses "?vcodecs=h264,hevc" (also accepts repeated params).
func parseCodecListQuery(r *http.Request, key string) []string {
	var out []string
	for _, raw := range r.URL.Query()[key] {
		for _, c := range strings.Split(raw, ",") {
			c = transcode.NormalizeCodec(c)
			if c != "" && len(c) <= 16 {
				out = append(out, c)
			}
		}
		if len(out) > 32 {
			break
		}
	}
	return out
}

// applyDeviceCapabilities reads vcodecs, acodecs and max_res from /api/stream/{id}.
func applyDeviceCapabilities(r *http.Request, prof *transcode.ClientProfile) {
	prof.ApplyDeviceCodecs(
		parseCodecListQuery(r, "vcodecs"),
		parseCodecListQuery(r, "acodecs"),
		transcode.ParseMaxRes(r.URL.Query().Get("max_res")),
	)
}

// optimizedKeyFor returns the R2 key of the ready H.264/AAC copy, if it matches the current source.
func optimizedKeyFor(meta map[string]any, sourceKey string) string {
	opt := strings.TrimSpace(metadataString(meta, "OptimizedKey"))
	if opt == "" || metadataString(meta, "OptimizedSourceKey") != sourceKey {
		return ""
	}
	return opt
}

func (a *API) buildHLSStreamURL(sc streamTokenContext, decision transcode.PlaybackDecision, media transcode.MediaProfile) string {
	mode, videoCopy, audioCopy := normalizeLiveDecision(decision, media)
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
		MaxHeight:           decision.MaxHeight,
		DurationSeconds:     media.DurationSeconds,
		Exp:                 time.Now().Add(a.streamTokenTTL()).Unix(),
	})
	return "/api/stream/" + url.PathEscape(sc.ItemID) + "/hls/" + tok + "/auto/index.m3u8"
}

func normalizeLiveDecision(decision transcode.PlaybackDecision, media transcode.MediaProfile) (mode string, videoCopy, audioCopy bool) {
	mode, videoCopy, audioCopy = decision.Mode, decision.VideoCopy, decision.AudioCopy
	if mode != "remux" && mode != "transcode" {
		vc := transcode.NormalizeCodec(media.VideoCodec)
		ac := transcode.NormalizeCodec(media.AudioCodec)
		if vc == "h264" || vc == "" {
			return "remux", true, ac == "aac" || ac == "mp3"
		}
		return "transcode", false, false
	}
	return
}

func (a *API) hlsParamsFromToken(payload *transcode.StreamTokenPayload, r2Key, variant string) transcode.HLSParams {
	p := transcode.HLSParams{
		SourceKey:       r2Key,
		Mode:            payload.Mode,
		VideoCopy:       payload.VideoCopy,
		AudioCopy:       payload.AudioCopy,
		AudioTrackOrder: payload.AudioTrackOrder,
		MaxHeight:       payload.MaxHeight,
		DurationSeconds: payload.DurationSeconds,
	}
	if variant == "force" {
		p.Mode, p.VideoCopy, p.AudioCopy = "transcode", false, false
	}
	ttl := a.streamTokenTTL()
	p.SourceURL = func(ctx context.Context) (string, error) { return a.r2.PresignGet(ctx, r2Key, ttl) }
	return p
}

func (a *API) verifyHLSRequest(w http.ResponseWriter, r *http.Request) (*transcode.StreamTokenPayload, string, string, bool) {
	if a.hls == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": "HLS no inicializado."})
		return nil, "", "", false
	}
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return nil, "", "", false
	}
	variant := chi.URLParam(r, "variant")
	if variant == "" {
		variant = "auto"
	}
	if variant != "auto" && variant != "force" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Variante inválida."})
		return nil, "", "", false
	}
	payload, err := transcode.VerifyStreamToken(a.cfg.EffectiveStreamSecret(), chi.URLParam(r, "st"))
	if err != nil || payload.ItemID != itemID || payload.UserID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "Invalid or expired stream token."})
		return nil, "", "", false
	}
	if variant == "force" && !payload.AllowForceTranscode {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "La transcodificación forzada no está permitida para este video."})
		return nil, "", "", false
	}
	return payload, itemID, variant, true
}

func writeHLSError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, transcode.ErrBusy):
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": err.Error()})
	case errors.Is(err, transcode.ErrSessionReplaced):
		writeJSON(w, http.StatusConflict, map[string]string{"status": "error", "message": err.Error()})
	case errors.Is(err, transcode.ErrSegmentNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": err.Error()})
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		writeJSON(w, http.StatusBadGateway, map[string]string{"status": "error", "message": err.Error()})
	}
}

// HLSPlaylist handles GET /api/stream/{itemId}/hls/{st}/{variant}/index.m3u8
// Opens (or replaces) the single user+video session and returns the media playlist.
func (a *API) HLSPlaylist(w http.ResponseWriter, r *http.Request) {
	payload, itemID, variant, ok := a.verifyHLSRequest(w, r)
	if !ok {
		return
	}
	// Backwards-compatible "?force=transcode": redirect to the force variant so relative segment URIs keep working.
	if variant == "auto" && strings.EqualFold(r.URL.Query().Get("force"), "transcode") {
		if !payload.AllowForceTranscode {
			writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "La transcodificación forzada no está permitida para este video."})
			return
		}
		http.Redirect(w, r, "../force/index.m3u8", http.StatusFound)
		return
	}

	// Full live authorization (revocation, Kids lock, permissions) on every playlist load.
	r2Key, status, msg := a.authorizeLiveStreamToken(r.Context(), payload)
	if status != http.StatusOK {
		writeJSON(w, status, map[string]string{"status": "error", "message": msg})
		return
	}
	if payload.R2Key != "" {
		r2Key = payload.R2Key // may be the optimized copy (validated above)
	}

	params := a.hlsParamsFromToken(payload, r2Key, variant)
	sessionKey := transcode.SessionKey(payload.UserID, itemID)
	ck := params.CacheKey()
	// Rate-limit only brand-new sessions; playlist refreshes of the same session are free.
	if !a.hls.HasSession(sessionKey, ck) && a.transcodeLimiter != nil && !a.transcodeLimiter.Allow(payload.UserID) {
		writeTooManyRequests(w, "Demasiadas solicitudes de transcodificación. Intenta nuevamente en unos segundos.", 15*time.Second)
		return
	}
	if _, err := a.hls.Open(sessionKey, params); err != nil {
		writeHLSError(w, err)
		return
	}
	body, err := a.hls.Playlist(r.Context(), sessionKey, ck)
	if err != nil {
		writeHLSError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	_, _ = w.Write(body)
}

// HLSSegment handles GET /api/stream/{itemId}/hls/{st}/{variant}/{segment}
func (a *API) HLSSegment(w http.ResponseWriter, r *http.Request) {
	payload, itemID, variant, ok := a.verifyHLSRequest(w, r)
	if !ok {
		return
	}
	n, ok := transcode.ParseSegmentName(chi.URLParam(r, "segment"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Segmento inválido."})
		return
	}
	r2Key := payload.R2Key
	if r2Key == "" {
		var status int
		var msg string
		r2Key, status, msg = a.authorizeLiveStreamToken(r.Context(), payload)
		if status != http.StatusOK {
			writeJSON(w, status, map[string]string{"status": "error", "message": msg})
			return
		}
	}
	params := a.hlsParamsFromToken(payload, r2Key, variant)
	sessionKey := transcode.SessionKey(payload.UserID, itemID)
	ck, err := a.hls.Ensure(sessionKey, params)
	if err != nil {
		writeHLSError(w, err)
		return
	}
	segPath, err := a.hls.Segment(r.Context(), sessionKey, ck, n)
	if err != nil {
		writeHLSError(w, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, segPath)
}

// HLSStop handles DELETE /api/stream/{itemId}/hls/{st} so players can free ffmpeg immediately.
func (a *API) HLSStop(w http.ResponseWriter, r *http.Request) {
	payload, itemID, _, ok := a.verifyHLSRequest(w, r)
	if !ok {
		return
	}
	a.hls.Stop(transcode.SessionKey(payload.UserID, itemID))
	w.WriteHeader(http.StatusNoContent)
}

func hlsCacheMaxBytes(gb int) int64 { return int64(gb) << 30 }
