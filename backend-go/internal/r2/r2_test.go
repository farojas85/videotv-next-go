package r2

import "testing"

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
}

func TestKeyFromMediaPath(t *testing.T) {
	got := KeyFromMediaPath("/media/movies/Inception (2010)/Inception (2010).mp4")
	if got != "movies/Inception (2010)/Inception (2010).mp4" {
		t.Fatalf("unexpected key: %s", got)
	}
}
