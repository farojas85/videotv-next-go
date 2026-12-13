package transcode

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

type ClientProfile struct {
	Client       string `json:"client"`
	SupportsHEVC bool   `json:"supports_hevc"`
	SupportsMKV  bool   `json:"supports_mkv"`
	SupportsAC3  bool   `json:"supports_ac3"`
	SupportsDTS  bool   `json:"supports_dts"`
	SupportsAV1  bool   `json:"supports_av1"`
	SupportsVP9  bool   `json:"supports_vp9"`
	// Explicit device capabilities sent via ?vcodecs=h264,hevc&acodecs=aac,ac3&max_res=1080.
	// When present they take precedence over the per-client defaults above.
	VideoCodecs []string `json:"vcodecs,omitempty"`
	AudioCodecs []string `json:"acodecs,omitempty"`
	MaxHeight   int      `json:"max_height,omitempty"`
}

// NormalizeCodec maps codec aliases to a canonical name (h264, hevc, av1, vp9, aac, ac3, eac3, dts...).
func NormalizeCodec(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	switch c {
	case "avc", "avc1", "h.264", "x264":
		return "h264"
	case "h265", "h.265", "hev1", "hvc1", "x265":
		return "hevc"
	case "av01":
		return "av1"
	case "vp09":
		return "vp9"
	case "ac-3":
		return "ac3"
	case "ec-3", "e-ac3", "e-ac-3":
		return "eac3"
	case "dca":
		return "dts"
	case "mp4a":
		return "aac"
	}
	return c
}

func codecListHas(list []string, codec string) bool {
	codec = NormalizeCodec(codec)
	for _, c := range list {
		if NormalizeCodec(c) == codec {
			return true
		}
	}
	return false
}

// ApplyDeviceCodecs overrides the Supports* flags from explicit codec lists.
func (c *ClientProfile) ApplyDeviceCodecs(vcodecs, acodecs []string, maxHeight int) {
	if len(vcodecs) > 0 {
		c.VideoCodecs = vcodecs
		c.SupportsHEVC = codecListHas(vcodecs, "hevc")
		c.SupportsVP9 = codecListHas(vcodecs, "vp9")
		c.SupportsAV1 = codecListHas(vcodecs, "av1")
	}
	if len(acodecs) > 0 {
		c.AudioCodecs = acodecs
		c.SupportsAC3 = codecListHas(acodecs, "ac3") || codecListHas(acodecs, "eac3")
		c.SupportsDTS = codecListHas(acodecs, "dts")
	}
	if maxHeight > 0 {
		c.MaxHeight = maxHeight
	}
}

// ParseMaxRes parses max_res values such as "1080", "720p", "1920x1080", "4k", "uhd".
func ParseMaxRes(raw string) int {
	return ParseHeight(raw)
}

// ParseHeight extracts a pixel height from resolution strings ("1920x1080", "1080p", "4K", "2160").
func ParseHeight(raw string) int {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0
	}
	switch s {
	case "4k", "uhd", "2160p":
		return 2160
	case "8k":
		return 4320
	case "2k", "qhd":
		return 1440
	case "fhd", "fullhd":
		return 1080
	case "hd":
		return 720
	case "sd":
		return 480
	}
	s = strings.ReplaceAll(s, "×", "x")
	if i := strings.LastIndex(s, "x"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimSuffix(s, "p")
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
		if n > 100000 {
			return 0
		}
	}
	return n
}

// DefaultClientProfile returns safe codec capabilities for a target platform.
// Future TV apps (Android TV, Apple TV, Tizen, webOS, Roku) can pass ?client=<name>
// plus explicit capability overrides (?supports_hevc=true&supports_mkv=true...).
func DefaultClientProfile(client string) ClientProfile {
	c := strings.ToLower(strings.TrimSpace(client))
	switch c {
	case "androidtv", "android", "firetv":
		return ClientProfile{
			Client:       c,
			SupportsHEVC: true,
			SupportsMKV:  true,
			SupportsAC3:  true,
			SupportsDTS:  false,
			SupportsAV1:  false,
			SupportsVP9:  true,
		}
	case "appletv", "tvos", "ios":
		return ClientProfile{
			Client:       c,
			SupportsHEVC: true,
			SupportsMKV:  false,
			SupportsAC3:  true,
			SupportsDTS:  false,
			SupportsAV1:  false,
			SupportsVP9:  false,
		}
	case "tizen", "webos":
		return ClientProfile{
			Client:       c,
			SupportsHEVC: true,
			SupportsMKV:  true,
			SupportsAC3:  true,
			SupportsDTS:  false,
			SupportsAV1:  false,
			SupportsVP9:  true,
		}
	case "roku":
		return ClientProfile{
			Client:       c,
			SupportsHEVC: true,
			SupportsMKV:  true,
			SupportsAC3:  true,
			SupportsDTS:  false,
			SupportsAV1:  false,
			SupportsVP9:  true,
		}
	default:
		return ClientProfile{
			Client:       "web",
			SupportsHEVC: false,
			SupportsMKV:  false,
			SupportsAC3:  false,
			SupportsDTS:  false,
			SupportsAV1:  false,
			SupportsVP9:  true,
		}
	}
}

type MediaProfile struct {
	Container       string `json:"container"`
	VideoCodec      string `json:"video_codec"`
	AudioCodec      string `json:"audio_codec"`
	Resolution      string `json:"resolution,omitempty"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
}

type PlaybackDecision struct {
	Mode          string `json:"recommended_mode"` // "direct" | "remux" | "transcode" | "hls"
	CanDirectPlay bool   `json:"can_direct_play"`
	VideoCopy     bool   `json:"video_copy"`
	AudioCopy     bool   `json:"audio_copy"`
	Reason        string `json:"reason"`
	MaxHeight     int    `json:"max_height,omitempty"` // >0 => downscale to this height while transcoding
}

var legacyContainers = map[string]bool{
	"avi":  true,
	"wmv":  true,
	"asf":  true,
	"flv":  true,
	"mpg":  true,
	"mpeg": true,
	"vob":  true,
	"divx": true,
	"3gp":  true,
	"rm":   true,
	"rmvb": true,
	"ts":   true,
	"m2ts": true,
}

var legacyVideoCodecs = map[string]bool{
	"mpeg4":      true,
	"msmpeg4v3":  true,
	"msmpeg4v2":  true,
	"msmpeg4v1":  true,
	"mpeg2video": true,
	"mpeg1video": true,
	"wmv1":       true,
	"wmv2":       true,
	"wmv3":       true,
	"vc1":        true,
	"vp6":        true,
	"vp6f":       true,
	"flv1":       true,
	"h263":       true,
	"mjpeg":      true,
	"divx":       true,
	"xvid":       true,
}

func ContainerFromKey(key string) string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(strings.TrimSpace(key))), ".")
	return ext
}

func isAudioDirectPlayable(audioCodec string, client ClientProfile) bool {
	ac := strings.ToLower(strings.TrimSpace(audioCodec))
	switch ac {
	case "":
		return true
	}
	if len(client.AudioCodecs) > 0 {
		return codecListHas(client.AudioCodecs, ac)
	}
	switch ac {
	case "aac", "mp3", "opus", "vorbis", "flac":
		return true
	case "ac3", "eac3", "ec-3", "ac-3":
		return client.SupportsAC3
	case "dts", "dca":
		return client.SupportsDTS
	default:
		return false
	}
}

func isVideoDirectPlayable(videoCodec string, client ClientProfile) bool {
	vc := strings.ToLower(strings.TrimSpace(videoCodec))
	if vc == "" {
		return true
	}
	if len(client.VideoCodecs) > 0 {
		return codecListHas(client.VideoCodecs, vc)
	}
	switch vc {
	case "h264", "avc", "avc1":
		return true
	case "hevc", "h265", "hev1", "hvc1":
		return client.SupportsHEVC
	case "vp9", "vp8":
		return client.SupportsVP9
	case "av1":
		return client.SupportsAV1
	default:
		if legacyVideoCodecs[vc] {
			return false
		}
		return false
	}
}

// DecidePlayback evaluates container, video codec, audio codec, resolution and client capabilities
// to pick the lowest-CPU compatible streaming strategy: direct > remux > transcode.
func DecidePlayback(media MediaProfile, client ClientProfile) PlaybackDecision {
	d := decidePlaybackBase(media, client)
	if d.Mode == "hls" {
		return d
	}
	// Source exceeds the device's max resolution => must re-encode video with a downscale.
	if client.MaxHeight > 0 {
		if h := ParseHeight(media.Resolution); h > client.MaxHeight {
			ac := NormalizeCodec(media.AudioCodec)
			return PlaybackDecision{
				Mode:      "transcode",
				VideoCopy: false,
				AudioCopy: ac == "aac" && isAudioDirectPlayable(ac, client),
				MaxHeight: client.MaxHeight,
				Reason:    fmt.Sprintf("Resolución %dp supera el máximo del dispositivo (%dp); transcodificación con reescalado.", h, client.MaxHeight),
			}
		}
	}
	// Remux keeps the original audio only if the device can decode it.
	if d.Mode == "remux" && d.AudioCopy && !isAudioDirectPlayable(media.AudioCodec, client) {
		d.AudioCopy = false
	}
	return d
}

func decidePlaybackBase(media MediaProfile, client ClientProfile) PlaybackDecision {
	container := strings.ToLower(strings.TrimSpace(media.Container))
	videoCodec := strings.ToLower(strings.TrimSpace(media.VideoCodec))
	audioCodec := strings.ToLower(strings.TrimSpace(media.AudioCodec))

	if container == "m3u8" {
		return PlaybackDecision{
			Mode:          "hls",
			CanDirectPlay: true,
			Reason:        "Manifiesto HLS directo desde Cloudflare R2.",
		}
	}

	// Legacy containers (AVI, WMV, FLV, MPG, etc.) almost never play reliably in browsers or TV apps
	if legacyContainers[container] {
		if videoCodec == "h264" || videoCodec == "avc" {
			audioOK := isAudioDirectPlayable(audioCodec, client) && (audioCodec == "aac" || audioCodec == "mp3")
			return PlaybackDecision{
				Mode:          "remux",
				CanDirectPlay: false,
				VideoCopy:     true,
				AudioCopy:     audioOK,
				Reason:        "Contenedor ." + container + " reempaquetado rápido a MP4 (video H.264 sin recodificar).",
			}
		}
		return PlaybackDecision{
			Mode:          "transcode",
			CanDirectPlay: false,
			VideoCopy:     false,
			AudioCopy:     false,
			Reason:        "Contenedor ." + container + " convertido al vuelo a H.264 + AAC universal.",
		}
	}

	videoOK := isVideoDirectPlayable(videoCodec, client)
	audioOK := isAudioDirectPlayable(audioCodec, client)

	containerOK := false
	switch container {
	case "mp4", "m4v", "webm":
		containerOK = true
	case "mkv":
		containerOK = client.SupportsMKV
	case "mov":
		containerOK = client.Client == "appletv" || client.Client == "tvos" || client.Client == "ios"
	}

	if containerOK && videoOK && audioOK {
		return PlaybackDecision{
			Mode:          "direct",
			CanDirectPlay: true,
			VideoCopy:     true,
			AudioCopy:     true,
			Reason:        "Reproducción directa desde Cloudflare R2 (0% CPU en servidor).",
		}
	}

	// If video is already H.264 (or supported in MP4 container), remux without re-encoding video!
	canCopyVideo := videoCodec == "h264" || videoCodec == "avc" || videoCodec == "avc1"
	canCopyAudio := audioCodec == "aac" || audioCodec == "mp3"
	if canCopyVideo {
		return PlaybackDecision{
			Mode:          "remux",
			CanDirectPlay: false,
			VideoCopy:     true,
			AudioCopy:     canCopyAudio,
			Reason:        "Remux rápido a MP4 compatible (copia de video H.264 + audio AAC).",
		}
	}

	return PlaybackDecision{
		Mode:          "transcode",
		CanDirectPlay: false,
		VideoCopy:     false,
		AudioCopy:     false,
		Reason:        "Transcodificación universal a H.264 + AAC para máxima compatibilidad.",
	}
}

type StreamTokenPayload struct {
	ItemID              string `json:"i"`
	UserID              string `json:"u,omitempty"`
	SessionVersion      int    `json:"sv,omitempty"`
	ProfileID           string `json:"p,omitempty"`
	IsKids              bool   `json:"kd,omitempty"`
	R2Key               string `json:"k"`
	Mode                string `json:"m"`
	VideoCopy           bool   `json:"vc"`
	AudioCopy           bool   `json:"ac"`
	AudioTrackOrder     int    `json:"ao,omitempty"`
	AllowForceTranscode bool   `json:"ft,omitempty"`
	MaxHeight           int    `json:"mh,omitempty"`
	DurationSeconds     int    `json:"d,omitempty"`
	Exp                 int64  `json:"e"`
}

func SignStreamToken(secret string, payload StreamTokenPayload) string {
	raw, _ := json.Marshal(payload)
	enc := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig
}

func VerifyStreamToken(secret, token string) (*StreamTokenPayload, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("stream token secret not configured")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("invalid stream token format")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return nil, errors.New("invalid stream token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid stream token encoding")
	}
	var payload StreamTokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("invalid stream token payload")
	}
	if time.Now().Unix() > payload.Exp {
		return nil, errors.New("stream token expired")
	}
	return &payload, nil
}
