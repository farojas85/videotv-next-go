package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const mediaCmdTimeout = 30 * time.Second

type TrackInfo struct {
	Index     int    `json:"index"`
	Codec     string `json:"codec"`
	Language  string `json:"language,omitempty"`
	Title     string `json:"title,omitempty"`
	Channels  int    `json:"channels,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
}

type EmbeddedTags struct {
	Title    string   `json:"title,omitempty"`
	Overview string   `json:"overview,omitempty"`
	Genres   []string `json:"genres,omitempty"`
	Year     int      `json:"year,omitempty"`
}

type ProbeInfo struct {
	DurationSeconds float64      `json:"duration_seconds"`
	DurationTicks   int64        `json:"duration_ticks"`
	Width           int          `json:"width"`
	Height          int          `json:"height"`
	Resolution      string       `json:"resolution,omitempty"`
	VideoCodec      string       `json:"video_codec,omitempty"`
	Bitrate         int64        `json:"bitrate,omitempty"`
	AudioTracks     []TrackInfo  `json:"audio_tracks,omitempty"`
	SubtitleTracks  []TrackInfo  `json:"subtitle_tracks,omitempty"`
	Tags            EmbeddedTags `json:"tags,omitempty"`
}

type MediaAnalyzer interface {
	Probe(ctx context.Context, sourceURL string) (*ProbeInfo, error)
	GenerateThumbnail(ctx context.Context, sourceURL string, seekSeconds float64) ([]byte, error)
}

type FFmpegAnalyzer struct {
	FFprobePath string
	FFmpegPath  string
}

func NewFFmpegAnalyzer(ffprobePath, ffmpegPath string) *FFmpegAnalyzer {
	if strings.TrimSpace(ffprobePath) == "" {
		ffprobePath = "ffprobe"
	}
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	return &FFmpegAnalyzer{
		FFprobePath: ffprobePath,
		FFmpegPath:  ffmpegPath,
	}
}

func (a *FFmpegAnalyzer) Probe(ctx context.Context, sourceURL string) (*ProbeInfo, error) {
	if strings.TrimSpace(sourceURL) == "" {
		return nil, fmt.Errorf("empty source URL")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, mediaCmdTimeout)
	defer cancel()

	ffprobeBin := a.FFprobePath
	if ffprobeBin == "" {
		ffprobeBin = "ffprobe"
	}

	cmd := exec.CommandContext(
		cmdCtx,
		ffprobeBin,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		sourceURL,
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("ffprobe failed: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("ffprobe failed: %w", err)
	}

	return ParseFFprobeJSON(stdout.Bytes())
}

func (a *FFmpegAnalyzer) GenerateThumbnail(ctx context.Context, sourceURL string, seekSeconds float64) ([]byte, error) {
	if strings.TrimSpace(sourceURL) == "" {
		return nil, fmt.Errorf("empty source URL")
	}
	if seekSeconds < 0 {
		seekSeconds = 0
	}

	cmdCtx, cancel := context.WithTimeout(ctx, mediaCmdTimeout)
	defer cancel()

	ffmpegBin := a.FFmpegPath
	if ffmpegBin == "" {
		ffmpegBin = "ffmpeg"
	}

	seekArg := strconv.FormatFloat(seekSeconds, 'f', 2, 64)
	cmd := exec.CommandContext(
		cmdCtx,
		ffmpegBin,
		"-hide_banner",
		"-loglevel", "error",
		"-ss", seekArg,
		"-i", sourceURL,
		"-frames:v", "1",
		"-q:v", "4",
		"-vf", "scale=640:-1",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("ffmpeg thumbnail failed: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("ffmpeg thumbnail failed: %w", err)
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("ffmpeg produced empty thumbnail output")
	}
	return stdout.Bytes(), nil
}

type ffprobeOutput struct {
	Format struct {
		Duration string            `json:"duration"`
		BitRate  string            `json:"bit_rate"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		Index     int               `json:"index"`
		CodecType string            `json:"codec_type"`
		CodecName string            `json:"codec_name"`
		Width     int               `json:"width"`
		Height    int               `json:"height"`
		Channels  int               `json:"channels"`
		Duration    string            `json:"duration"`
		BitRate     string            `json:"bit_rate"`
		Tags        map[string]string `json:"tags"`
		Disposition map[string]int    `json:"disposition"`
	} `json:"streams"`
}

// ParseFFprobeJSON parses the JSON output of ffprobe -show_format -show_streams.
func ParseFFprobeJSON(data []byte) (*ProbeInfo, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("empty ffprobe output")
	}

	var raw ffprobeOutput
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid ffprobe json: %w", err)
	}

	info := &ProbeInfo{}

	if d, err := strconv.ParseFloat(strings.TrimSpace(raw.Format.Duration), 64); err == nil && d > 0 {
		info.DurationSeconds = d
		info.DurationTicks = int64(d * 10_000_000)
	}
	if br, err := strconv.ParseInt(strings.TrimSpace(raw.Format.BitRate), 10, 64); err == nil && br > 0 {
		info.Bitrate = br
	}

	info.Tags = parseEmbeddedTags(raw.Format.Tags)

	for _, s := range raw.Streams {
		switch s.CodecType {
		case "video":
			if info.VideoCodec == "" {
				info.VideoCodec = s.CodecName
				info.Width = s.Width
				info.Height = s.Height
				info.Resolution = classifyResolution(s.Width, s.Height)
			}
			if info.DurationSeconds == 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(s.Duration), 64); err == nil && d > 0 {
					info.DurationSeconds = d
					info.DurationTicks = int64(d * 10_000_000)
				}
			}
		case "audio":
			info.AudioTracks = append(info.AudioTracks, TrackInfo{
				Index:     s.Index,
				Codec:     s.CodecName,
				Language:  tagLookup(s.Tags, "language"),
				Title:     tagLookup(s.Tags, "title"),
				Channels:  s.Channels,
				IsDefault: s.Disposition["default"] == 1,
			})
		case "subtitle":
			info.SubtitleTracks = append(info.SubtitleTracks, TrackInfo{
				Index:     s.Index,
				Codec:     s.CodecName,
				Language:  tagLookup(s.Tags, "language"),
				Title:     tagLookup(s.Tags, "title"),
				IsDefault: s.Disposition["default"] == 1,
			})
		}
	}

	return info, nil
}

func classifyResolution(width, height int) string {
	switch {
	case width >= 3800 || height >= 2160:
		return "4K"
	case width >= 2500 || height >= 1440:
		return "1440p"
	case width >= 1900 || height >= 1080:
		return "1080p"
	case width >= 1200 || height >= 720:
		return "720p"
	case height >= 480:
		return "480p"
	case height > 0:
		return fmt.Sprintf("%dp", height)
	default:
		return ""
	}
}

func tagLookup(tags map[string]string, key string) string {
	for k, v := range tags {
		if strings.EqualFold(k, key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func parseEmbeddedTags(tags map[string]string) EmbeddedTags {
	if len(tags) == 0 {
		return EmbeddedTags{}
	}

	var out EmbeddedTags
	out.Title = tagLookup(tags, "title")

	for _, key := range []string{"synopsis", "description", "comment"} {
		if v := tagLookup(tags, key); v != "" {
			out.Overview = v
			break
		}
	}

	if rawGenre := tagLookup(tags, "genre"); rawGenre != "" {
		out.Genres = splitGenres(rawGenre)
	}

	for _, key := range []string{"date", "year"} {
		if y := extractEmbeddedYear(tagLookup(tags, key)); y > 0 {
			out.Year = y
			break
		}
	}

	return out
}

func splitGenres(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '/'
	})
	genres := make([]string, 0, len(parts))
	for _, part := range parts {
		if g := strings.TrimSpace(part); g != "" {
			genres = append(genres, g)
		}
	}
	return genres
}

func extractEmbeddedYear(raw string) int {
	raw = strings.TrimSpace(raw)
	if len(raw) < 4 {
		return 0
	}
	y, err := strconv.Atoi(raw[:4])
	if err != nil {
		return 0
	}
	if y < 1900 || y > 2099 {
		return 0
	}
	return y
}
