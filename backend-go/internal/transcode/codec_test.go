package transcode

import (
	"testing"
	"time"
)

func TestDecidePlayback_WebAndTVClients(t *testing.T) {
	web := DefaultClientProfile("web")
	androidTV := DefaultClientProfile("androidtv")
	appleTV := DefaultClientProfile("appletv")

	// 1. AVI legacy file on Web -> transcode
	d1 := DecidePlayback(MediaProfile{Container: "avi", VideoCodec: "mpeg4", AudioCodec: "mp3"}, web)
	if d1.Mode != "transcode" || d1.CanDirectPlay {
		t.Fatalf("expected transcode for avi/mpeg4 on web, got %+v", d1)
	}

	// 2. MKV with H.264 + AC3 on Web -> fast remux (video copy, transcode audio)
	d2 := DecidePlayback(MediaProfile{Container: "mkv", VideoCodec: "h264", AudioCodec: "ac3"}, web)
	if d2.Mode != "remux" || !d2.VideoCopy || d2.AudioCopy {
		t.Fatalf("expected remux (video copy, audio transcode) for mkv/h264/ac3 on web, got %+v", d2)
	}

	// 3. Same MKV with H.264 + AC3 on Android TV -> direct play (0% CPU)
	d3 := DecidePlayback(MediaProfile{Container: "mkv", VideoCodec: "h264", AudioCodec: "ac3"}, androidTV)
	if d3.Mode != "direct" || !d3.CanDirectPlay {
		t.Fatalf("expected direct play for mkv/h264/ac3 on androidtv, got %+v", d3)
	}

	// 4. MP4 with H.264 + AAC on Web -> direct play
	d4 := DecidePlayback(MediaProfile{Container: "mp4", VideoCodec: "h264", AudioCodec: "aac"}, web)
	if d4.Mode != "direct" || !d4.CanDirectPlay {
		t.Fatalf("expected direct play for mp4/h264/aac on web, got %+v", d4)
	}

	// 5. MP4 with HEVC + AAC -> transcode on Web, direct on Apple TV
	d5Web := DecidePlayback(MediaProfile{Container: "mp4", VideoCodec: "hevc", AudioCodec: "aac"}, web)
	if d5Web.Mode != "transcode" {
		t.Fatalf("expected transcode for hevc on web, got %+v", d5Web)
	}
	d5Apple := DecidePlayback(MediaProfile{Container: "mp4", VideoCodec: "hevc", AudioCodec: "aac"}, appleTV)
	if d5Apple.Mode != "direct" || !d5Apple.CanDirectPlay {
		t.Fatalf("expected direct for mp4/hevc/aac on appletv, got %+v", d5Apple)
	}
}

func TestStreamTokenRoundTripAndExpiry(t *testing.T) {
	secret := "super-secret-key"
	tok := SignStreamToken(secret, StreamTokenPayload{
		ItemID:    "abc123",
		R2Key:     "movies/Evil Dead (2013)/Evil Dead (2013).avi",
		Mode:      "transcode",
		VideoCopy: false,
		AudioCopy: false,
		Exp:       time.Now().Add(time.Hour).Unix(),
	})

	parsed, err := VerifyStreamToken(secret, tok)
	if err != nil {
		t.Fatalf("unexpected verify error: %v", err)
	}
	if parsed.ItemID != "abc123" || parsed.Mode != "transcode" {
		t.Fatalf("unexpected payload: %+v", parsed)
	}

	if _, err := VerifyStreamToken("wrong-secret", tok); err == nil {
		t.Fatal("expected signature error for wrong secret")
	}

	expired := SignStreamToken(secret, StreamTokenPayload{
		ItemID: "abc123",
		R2Key:  "movies/a.avi",
		Mode:   "transcode",
		Exp:    time.Now().Add(-time.Minute).Unix(),
	})
	if _, err := VerifyStreamToken(secret, expired); err == nil {
		t.Fatal("expected expiry error")
	}
}
