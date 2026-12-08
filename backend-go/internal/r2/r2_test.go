package r2

import (
	"bytes"
	"context"
	"testing"
)

func TestBuildMediaKey_SanitizationAndAllowlist(t *testing.T) {
	key, mime, err := BuildMediaKey("show", "Breaking Bad", 2008, 1, 1, "../../evil/Pilot", "pilot.mp4", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mime != "video/mp4" {
		t.Fatalf("expected video/mp4, got %s", mime)
	}
	if key != "shows/Breaking Bad (2008)/Season 01/Breaking Bad - S01E01 - evilPilot.mp4" {
		t.Fatalf("unexpected key: %s", key)
	}

	if _, _, err := BuildMediaKey("movie", "Test", 2025, 0, 0, "", "payload.html", ""); err == nil {
		t.Fatal("expected unsupported extension error for .html")
	}

	adultKey, adultMime, err := BuildMediaKey("adult", "Midnight Club", 2025, 0, 0, "", "video.mp4", "")
	if err != nil {
		t.Fatalf("unexpected adult error: %v", err)
	}
	if adultMime != "video/mp4" {
		t.Fatalf("expected video/mp4, got %s", adultMime)
	}
	if adultKey != "adult/Midnight Club (2025)/Midnight Club (2025).mp4" {
		t.Fatalf("unexpected adult key: %s", adultKey)
	}

	noYearKey, _, err := BuildMediaKey("movie", "Saving Private Ryan", 0, 0, 0, "", "ryan.mp4", "")
	if err != nil {
		t.Fatalf("unexpected no-year error: %v", err)
	}
	if noYearKey != "movies/Saving Private Ryan/Saving Private Ryan.mp4" {
		t.Fatalf("unexpected no-year key: %s", noYearKey)
	}

	posterKey, posterMime, err := BuildPosterKey("Inception", 2010, "cover.webp")
	if err != nil {
		t.Fatalf("unexpected poster error: %v", err)
	}
	if posterMime != "image/webp" {
		t.Fatalf("expected image/webp, got %s", posterMime)
	}
	if len(posterKey) == 0 || posterKey[:8] != "posters/" {
		t.Fatalf("unexpected poster key: %s", posterKey)
	}
}

func TestKeyFromMediaPath(t *testing.T) {
	got := KeyFromMediaPath("/media/movies/Inception (2010)/Inception (2010).mp4")
	if got != "movies/Inception (2010)/Inception (2010).mp4" {
		t.Fatalf("unexpected key: %s", got)
	}
}

func TestClient_IsConfiguredAndUnconfiguredErrors(t *testing.T) {
	unconfigured := NewClient("", "", "videotv-media", "")
	if unconfigured.IsConfigured() {
		t.Fatal("expected unconfigured client to report IsConfigured() == false")
	}

	if _, err := unconfigured.ListObjects(context.Background(), "movies/"); err == nil {
		t.Fatal("expected error from ListObjects when client is unconfigured")
	}

	if err := unconfigured.PutObject(context.Background(), "previews/abc.jpg", "image/jpeg", bytes.NewReader([]byte("jpg"))); err == nil {
		t.Fatal("expected error from PutObject when client is unconfigured")
	}

	configured := NewClient("ak", "sk", "videotv-media", "https://example.r2.cloudflarestorage.com")
	if !configured.IsConfigured() {
		t.Fatal("expected configured client to report IsConfigured() == true")
	}
}
