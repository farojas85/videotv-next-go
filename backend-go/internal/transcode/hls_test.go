package transcode

import (
	"strings"
	"testing"
)

func TestParseHeight(t *testing.T) {
	cases := map[string]int{"1920x1080": 1080, "1080p": 1080, "720": 720, "4k": 2160, "3840×2160": 2160, "": 0, "abc": 0}
	for in, want := range cases {
		if got := ParseHeight(in); got != want {
			t.Errorf("ParseHeight(%q)=%d want %d", in, got, want)
		}
	}
}

func TestDecideWithDeviceCodecs(t *testing.T) {
	media := MediaProfile{Container: "mkv", VideoCodec: "hevc", AudioCodec: "eac3", Resolution: "3840x2160"}

	c := DefaultClientProfile("androidtv")
	c.ApplyDeviceCodecs([]string{"h264", "h265"}, []string{"aac", "ec-3"}, 0)
	if d := DecidePlayback(media, c); d.Mode != "direct" {
		t.Fatalf("expected direct, got %+v", d)
	}

	c.ApplyDeviceCodecs([]string{"h264"}, nil, 0)
	if d := DecidePlayback(media, c); d.Mode != "transcode" {
		t.Fatalf("expected transcode without hevc support, got %+v", d)
	}

	c = DefaultClientProfile("androidtv")
	c.ApplyDeviceCodecs(nil, nil, 1080)
	d := DecidePlayback(media, c)
	if d.Mode != "transcode" || d.MaxHeight != 1080 {
		t.Fatalf("expected downscale transcode, got %+v", d)
	}

	h264 := MediaProfile{Container: "mkv", VideoCodec: "h264", AudioCodec: "dts", Resolution: "1920x1080"}
	d = DecidePlayback(h264, DefaultClientProfile("web"))
	if d.Mode != "remux" || !d.VideoCopy || d.AudioCopy {
		t.Fatalf("expected remux with audio transcode, got %+v", d)
	}
}

func TestOptimizeArgs(t *testing.T) {
	o := NewOptimizer("ffmpeg", "", 1, 2, nil)
	args, copied := o.BuildOptimizeArgs("src", "out.mp4", "avc1")
	joined := strings.Join(args, " ")
	if !copied || !strings.Contains(joined, "-c:v copy") || !strings.Contains(joined, "-ac 2") || !strings.Contains(joined, "+faststart") {
		t.Fatalf("unexpected h264 args: %s", joined)
	}
	args, copied = o.BuildOptimizeArgs("src", "out.mp4", "hevc")
	if copied || !strings.Contains(strings.Join(args, " "), "libx264") {
		t.Fatalf("hevc must be re-encoded: %v", args)
	}
	if OptimizedKeyFor("movies/A (2020)/A.mkv") != "optimized/movies/A (2020)/A.mp4" {
		t.Fatal("bad optimized key")
	}
}

func TestHLSPlaylistAndParams(t *testing.T) {
	pl := string(buildVODPlaylist(20))
	if strings.Count(pl, "#EXTINF") != 4 || !strings.Contains(pl, "#EXTINF:2.000,\nseg_00003.ts") || !strings.Contains(pl, "#EXT-X-ENDLIST") {
		t.Fatalf("bad playlist:\n%s", pl)
	}
	if n, ok := ParseSegmentName("seg_00042.ts"); !ok || n != 42 {
		t.Fatal("segment parse failed")
	}
	if _, ok := ParseSegmentName("../etc/passwd"); ok {
		t.Fatal("must reject traversal")
	}

	m := NewHLSManager(NewStreamer("ffmpeg", 2, 2), t.TempDir(), 0, 0)
	p := HLSParams{SourceKey: "a.mkv", Mode: "transcode", DurationSeconds: 60}
	args := strings.Join(m.buildHLSArgs("src", "dir", p, 5), " ")
	for _, want := range []string{"-ss 30.000", "-hls_time 6", "-start_number 5", "-output_ts_offset 30.000", "libx264", "-ac 2"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	if p.CacheKey() == (HLSParams{SourceKey: "a.mkv", Mode: "transcode", DurationSeconds: 60, MaxHeight: 720}).CacheKey() {
		t.Fatal("cache key must depend on max height")
	}

	// Session replacement: same user+video, different rendition => old one detached.
	ck1, err := m.Open("u|i", p) // synthetic => no ffmpeg started yet
	if err != nil {
		t.Fatal(err)
	}
	p2 := p
	p2.AudioTrackOrder = 1
	ck2, err := m.Open("u|i", p2)
	if err != nil || ck1 == ck2 {
		t.Fatalf("open2: %v", err)
	}
	if m.HasSession("u|i", ck1) || !m.HasSession("u|i", ck2) {
		t.Fatal("session was not replaced")
	}
	if _, err := m.Ensure("u|i", p); err != ErrSessionReplaced {
		t.Fatalf("expected ErrSessionReplaced, got %v", err)
	}
}
