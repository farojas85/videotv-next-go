package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"videotv-backend/internal/r2"
)

func TestServerInfoEndpoint(t *testing.T) {
	api := &API{}
	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	rec := httptest.NewRecorder()

	api.ServerInfo(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload["app"] != "VideoTV" || payload["auth_mode"] != "username" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestTokenTTLForClient(t *testing.T) {
	if got := tokenTTLForClient("", false); got != 24*time.Hour {
		t.Fatalf("expected 24h for default web, got %v", got)
	}
	if got := tokenTTLForClient("web", false); got != 24*time.Hour {
		t.Fatalf("expected 24h for web, got %v", got)
	}
	for _, c := range []string{"android", "androidtv", "flutter", "firetv", "ios"} {
		if got := tokenTTLForClient(c, false); got != 30*24*time.Hour {
			t.Fatalf("expected 30d for %s, got %v", c, got)
		}
	}
	if got := tokenTTLForClient("web", true); got != 30*24*time.Hour {
		t.Fatalf("expected 30d when remember=true, got %v", got)
	}
}

func TestInferSubtitleLanguageAndResolve(t *testing.T) {
	cases := map[string]string{
		"movies/Demo (2025)/Demo (2025).es.vtt":  "es",
		"movies/Demo (2025)/Demo (2025).en.srt":  "en",
		"movies/Demo (2025)/Demo (2025).es-mx.vtt": "es-mx",
		"movies/Demo (2025)/Demo (2025).srt":     "und",
	}
	for key, want := range cases {
		if got := inferSubtitleLanguage(key); got != want {
			t.Errorf("inferSubtitleLanguage(%q) = %q, want %q", key, got, want)
		}
	}

	api := &API{r2: r2.NewClient("", "", "test-bucket", "")}
	subs := api.resolveExternalSubtitles(context.Background(), map[string]any{
		"ExternalSubtitles": []any{
			"movies/Demo (2025)/Demo (2025).es.vtt",
			"movies/Demo (2025)/Demo (2025).en.srt",
		},
	})
	if len(subs) != 2 {
		t.Fatalf("expected 2 subtitles, got %d", len(subs))
	}
	if subs[0].Language != "es" || subs[0].Format != "vtt" || subs[0].URL == "" {
		t.Fatalf("unexpected first subtitle: %+v", subs[0])
	}
	if subs[1].Language != "en" || subs[1].Format != "srt" || subs[1].URL == "" {
		t.Fatalf("unexpected second subtitle: %+v", subs[1])
	}
}
