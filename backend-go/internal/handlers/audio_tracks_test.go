package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"videotv-backend/internal/config"
	"videotv-backend/internal/transcode"
)

func TestResolveAudioSelection_DefaultsToSpanishOverEnglishDefault(t *testing.T) {
	meta := map[string]any{
		"AudioTracks": []any{
			map[string]any{"index": float64(1), "codec": "ac3", "language": "eng", "title": "English 5.1", "channels": float64(6), "is_default": true},
			map[string]any{"index": float64(2), "codec": "aac", "language": "spa", "title": "Latino", "channels": float64(2), "is_default": false},
		},
	}

	sel := resolveAudioSelection(meta, nil, nil, "es")
	if !sel.HasMultiple {
		t.Fatal("expected HasMultiple=true")
	}
	if sel.Selected == nil || sel.SelectedStreamIndex == nil || sel.SelectedTrackOrder == nil {
		t.Fatalf("expected selected track, got %+v", sel)
	}
	if *sel.SelectedStreamIndex != 2 || *sel.SelectedTrackOrder != 1 {
		t.Fatalf("expected Spanish track (index=2, order=1), got index=%d order=%d", *sel.SelectedStreamIndex, *sel.SelectedTrackOrder)
	}
	if sel.Tracks[0].IsSelected || !sel.Tracks[1].IsSelected {
		t.Fatalf("expected only track 1 selected, got %+v", sel.Tracks)
	}
	if sel.Tracks[1].LanguageCode == nil || *sel.Tracks[1].LanguageCode != "es" {
		t.Fatalf("expected normalized language_code 'es', got %+v", sel.Tracks[1].LanguageCode)
	}
	if !strings.Contains(sel.Tracks[1].DisplayTitle, "Español") || !strings.Contains(sel.Tracks[1].DisplayTitle, "AAC 2.0") {
		t.Fatalf("unexpected display title: %q", sel.Tracks[1].DisplayTitle)
	}
}

func TestResolveAudioSelection_InfersUndTaggedSpanishAndPrefersLatino(t *testing.T) {
	meta := map[string]any{
		"AudioTracks": []any{
			map[string]any{"index": float64(1), "codec": "aac", "language": "eng", "title": "Original", "channels": float64(2)},
			map[string]any{"index": float64(2), "codec": "ac3", "language": "spa", "title": "Castellano", "channels": float64(6)},
			map[string]any{"index": float64(3), "codec": "ac3", "language": "und", "title": "Español Latino", "channels": float64(6)},
		},
	}

	sel := resolveAudioSelection(meta, nil, nil, "es")
	if sel.Selected == nil || sel.Selected.Index != 3 || sel.Selected.TrackOrder != 2 {
		t.Fatalf("expected Latino track (index=3, order=2), got %+v", sel.Selected)
	}
	if sel.Tracks[2].LanguageCode == nil || *sel.Tracks[2].LanguageCode != "es" {
		t.Fatalf("expected und+Latino inferred as 'es', got %+v", sel.Tracks[2].LanguageCode)
	}
}

func TestResolveAudioSelection_ExplicitStreamIndexAndOrderOverride(t *testing.T) {
	meta := map[string]any{
		"AudioTracks": []any{
			map[string]any{"index": float64(1), "codec": "ac3", "language": "eng", "channels": float64(6)},
			map[string]any{"index": float64(2), "codec": "aac", "language": "spa", "channels": float64(2)},
		},
	}

	idx1 := 1
	selByIdx := resolveAudioSelection(meta, &idx1, nil, "es")
	if !selByIdx.ExplicitlyRequested || selByIdx.Selected == nil || selByIdx.Selected.Index != 1 || selByIdx.Selected.TrackOrder != 0 {
		t.Fatalf("expected explicit index=1 -> order=0, got %+v", selByIdx)
	}

	order0 := 0
	selByOrder := resolveAudioSelection(meta, nil, &order0, "es")
	if !selByOrder.ExplicitlyRequested || selByOrder.Selected == nil || selByOrder.Selected.Index != 1 {
		t.Fatalf("expected explicit order=0 -> index=1, got %+v", selByOrder)
	}
}

func TestExtractPreferredAudioLanguagePrecedence(t *testing.T) {
	reqDefault := httptest.NewRequest(http.MethodGet, "/api/stream/item1", nil)
	if got := extractPreferredAudioLanguage(reqDefault, nil); got != "es" {
		t.Fatalf("expected default 'es', got %q", got)
	}
	if got := extractPreferredAudioLanguage(reqDefault, map[string]any{"audio_language": "en"}); got != "en" {
		t.Fatalf("expected profile pref 'en', got %q", got)
	}

	reqOverride := httptest.NewRequest(http.MethodGet, "/api/stream/item1?preferred_audio_language=jpn", nil)
	if got := extractPreferredAudioLanguage(reqOverride, map[string]any{"audio_language": "en"}); got != "ja" {
		t.Fatalf("expected query override 'ja', got %q", got)
	}
}

func TestWebVsAndroidTVMultiAudioDecisionAndTokenBinding(t *testing.T) {
	meta := map[string]any{
		"VideoCodec": "h264",
		"AudioTracks": []any{
			map[string]any{"index": float64(1), "codec": "aac", "language": "eng", "channels": float64(2)},
			map[string]any{"index": float64(2), "codec": "aac", "language": "spa", "channels": float64(2)},
		},
	}
	audioSel := resolveAudioSelection(meta, nil, nil, "es")
	media := extractMediaProfileWithAudio(meta, "movies/Demo/Demo.mp4", audioSel.Selected.Codec)

	// Web client: Track 1 (Spanish) on MP4 promotes Direct Play -> fast Remux so browser hears Spanish
	webProfile := transcode.DefaultClientProfile("web")
	webDec := applyWebMultiAudioDecision(transcode.DecidePlayback(media, webProfile), media, webProfile, audioSel)
	if webDec.Mode != "remux" || !webDec.VideoCopy || !webDec.AudioCopy || webDec.CanDirectPlay {
		t.Fatalf("expected web fast remux (video+audio copy) for non-default Spanish track, got %+v", webDec)
	}

	// Android TV: stays Direct Play (0% VPS CPU) while compatible_stream_url token carries AudioTrackOrder=1
	tvProfile := transcode.DefaultClientProfile("androidtv")
	tvMedia := extractMediaProfileWithAudio(meta, "movies/Demo/Demo.mkv", audioSel.Selected.Codec)
	tvDec := applyWebMultiAudioDecision(transcode.DecidePlayback(tvMedia, tvProfile), tvMedia, tvProfile, audioSel)
	if tvDec.Mode != "direct" || !tvDec.CanDirectPlay {
		t.Fatalf("expected androidtv direct play for multi-audio mkv, got %+v", tvDec)
	}

	api := &API{
		cfg: config.Config{
			JWTSecret:           strings.Repeat("k", 40),
			StreamURLTTLMinutes: 60,
		},
	}
	compatURL := api.buildCompatibleStreamURL(streamTokenContext{
		ItemID:              "item1",
		UserID:              "u1",
		R2Key:               "movies/Demo/Demo.mkv",
		AudioTrackOrder:     audioSel.Selected.TrackOrder,
		AllowForceTranscode: true,
	}, tvDec, tvMedia)
	stPos := strings.Index(compatURL, "st=")
	if stPos < 0 {
		t.Fatalf("missing st token in %q", compatURL)
	}
	payload, err := transcode.VerifyStreamToken(api.cfg.EffectiveStreamSecret(), compatURL[stPos+3:])
	if err != nil {
		t.Fatalf("verify token failed: %v", err)
	}
	if payload.AudioTrackOrder != 1 || payload.Mode != "remux" || !payload.VideoCopy {
		t.Fatalf("expected fallback token with AudioTrackOrder=1 and fast remux, got %+v", payload)
	}
}
