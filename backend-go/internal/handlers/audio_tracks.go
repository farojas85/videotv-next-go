package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"videotv-backend/internal/scanner"
)

// AudioTrackDTO is the enriched audio track descriptor returned inside GET /api/stream/{itemId}.
type AudioTrackDTO struct {
	Index        int     `json:"index"`
	TrackOrder   int     `json:"track_order"`
	DisplayTitle string  `json:"display_title"`
	Title        string  `json:"title,omitempty"`
	Language     string  `json:"language"`
	LanguageCode *string `json:"language_code"`
	Codec        string  `json:"codec"`
	Channels     int     `json:"channels,omitempty"`
	IsDefault    bool    `json:"is_default"`
	IsSelected   bool    `json:"is_selected"`
}

// AudioSelectionResult summarizes the resolved audio track and all available tracks for a media item.
type AudioSelectionResult struct {
	Tracks              []AudioTrackDTO
	Selected            *AudioTrackDTO
	SelectedStreamIndex *int
	SelectedTrackOrder  *int
	PreferredLanguage   string
	HasMultiple         bool
	ExplicitlyRequested bool
}

var languageAliasMap = map[string]string{
	// Spanish
	"es": "es", "spa": "es", "esp": "es", "es-419": "es", "es-mx": "es",
	"es-es": "es", "es-la": "es", "es-us": "es", "es-ar": "es", "es-co": "es",
	"es-cl": "es", "es-pe": "es", "lat": "es", "latino": "es", "spanish": "es",
	"espanol": "es", "español": "es", "castellano": "es", "cast": "es",
	// English
	"en": "en", "eng": "en", "en-us": "en", "en-gb": "en", "en-ca": "en",
	"english": "en", "ingles": "en", "inglés": "en",
	// Japanese
	"ja": "ja", "jpn": "ja", "jap": "ja", "japanese": "ja", "japones": "ja", "japonés": "ja",
	// Portuguese
	"pt": "pt", "por": "pt", "pt-br": "pt", "pt-pt": "pt", "portuguese": "pt", "portugues": "pt", "portugués": "pt",
	// French
	"fr": "fr", "fre": "fr", "fra": "fr", "fr-fr": "fr", "fr-ca": "fr", "french": "fr", "frances": "fr", "francés": "fr",
	// Italian
	"it": "it", "ita": "it", "italian": "it", "italiano": "it",
	// German
	"de": "de", "ger": "de", "deu": "de", "german": "de", "aleman": "de", "alemán": "de",
	// Korean
	"ko": "ko", "kor": "ko", "korean": "ko", "coreano": "ko",
	// Chinese
	"zh": "zh", "chi": "zh", "zho": "zh", "zh-cn": "zh", "zh-tw": "zh", "chinese": "zh", "chino": "zh", "mandarin": "zh",
	// Russian
	"ru": "ru", "rus": "ru", "russian": "ru", "ruso": "ru",
}

var languageDisplayNames = map[string]string{
	"es": "Español",
	"en": "Inglés",
	"ja": "Japonés",
	"pt": "Portugués",
	"fr": "Francés",
	"it": "Italiano",
	"de": "Alemán",
	"ko": "Coreano",
	"zh": "Chino",
	"ru": "Ruso",
}

// normalizeLanguageCode converts ISO 639-2/B, BCP-47, or descriptive track titles into ISO 639-1 (e.g. "es", "en").
func normalizeLanguageCode(rawLang, title string) string {
	cleanLang := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(rawLang, "_", "-")))
	if cleanLang != "" && cleanLang != "und" && cleanLang != "unknown" && cleanLang != "unk" && cleanLang != "mul" {
		if iso, ok := languageAliasMap[cleanLang]; ok {
			return iso
		}
		if idx := strings.IndexByte(cleanLang, '-'); idx > 0 {
			prefix := cleanLang[:idx]
			if iso, ok := languageAliasMap[prefix]; ok {
				return iso
			}
			if len(prefix) == 2 && isASCIIAlpha(prefix) {
				return prefix
			}
		}
		if len(cleanLang) == 2 && isASCIIAlpha(cleanLang) {
			return cleanLang
		}
	}

	// Fallback: infer language from container track title (very common in MKVs tagged as "und")
	cleanTitle := strings.ToLower(strings.TrimSpace(title))
	if cleanTitle != "" {
		spanishHints := []string{"español", "espanol", "spanish", "latino", "latam", "castellano", "es-419", "es-mx", "es-la", "esp"}
		for _, hint := range spanishHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "es"
			}
		}
		englishHints := []string{"english", "inglés", "ingles", "eng"}
		for _, hint := range englishHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "en"
			}
		}
		japaneseHints := []string{"japanese", "japonés", "japones", "jpn"}
		for _, hint := range japaneseHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "ja"
			}
		}
		portugueseHints := []string{"portuguese", "portugués", "portugues", "brasil", "brazilian", "pt-br"}
		for _, hint := range portugueseHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "pt"
			}
		}
		frenchHints := []string{"french", "francés", "frances", "français", "francais"}
		for _, hint := range frenchHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "fr"
			}
		}
		italianHints := []string{"italian", "italiano"}
		for _, hint := range italianHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "it"
			}
		}
		germanHints := []string{"german", "alemán", "aleman", "deutsch"}
		for _, hint := range germanHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "de"
			}
		}
		koreanHints := []string{"korean", "coreano"}
		for _, hint := range koreanHints {
			if containsWordOrToken(cleanTitle, hint) {
				return "ko"
			}
		}
	}

	return ""
}

func isASCIIAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return len(s) > 0
}

func containsWordOrToken(haystack, needle string) bool {
	if len(needle) >= 5 || strings.Contains(needle, "-") {
		return strings.Contains(haystack, needle)
	}
	fields := strings.FieldsFunc(haystack, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-'
	})
	for _, f := range fields {
		if f == needle {
			return true
		}
	}
	return false
}

func isLatinSpanishTrack(rawLang, title string) bool {
	combined := strings.ToLower(strings.TrimSpace(rawLang + " " + title))
	for _, kw := range []string{"latino", "latam", "es-419", "es-mx", "es-la", "mx", "lat"} {
		if containsWordOrToken(combined, kw) {
			return true
		}
	}
	return false
}

func formatChannels(ch int) string {
	switch ch {
	case 0:
		return ""
	case 1:
		return "Mono"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	default:
		return fmt.Sprintf("%dch", ch)
	}
}

func formatAudioDisplayTitle(trackOrder int, title, langCode, rawLang, codec string, channels int) string {
	cleanTitle := strings.TrimSpace(title)
	langLabel := languageDisplayNames[langCode]
	if langLabel == "" && langCode != "" {
		langLabel = strings.ToUpper(langCode)
	}
	if langLabel == "" {
		trimmedRaw := strings.TrimSpace(rawLang)
		if trimmedRaw != "" && !strings.EqualFold(trimmedRaw, "und") && !strings.EqualFold(trimmedRaw, "unknown") {
			langLabel = strings.ToUpper(trimmedRaw)
		}
	}

	var base string
	switch {
	case cleanTitle != "" && langLabel != "":
		lowerTitle := strings.ToLower(cleanTitle)
		lowerLabel := strings.ToLower(langLabel)
		if strings.Contains(lowerTitle, lowerLabel) ||
			(langCode == "es" && (strings.Contains(lowerTitle, "espanol") || strings.Contains(lowerTitle, "español") || strings.Contains(lowerTitle, "castellano"))) ||
			(langCode == "en" && (strings.Contains(lowerTitle, "english") || strings.Contains(lowerTitle, "ingles") || strings.Contains(lowerTitle, "inglés"))) {
			base = cleanTitle
		} else {
			base = fmt.Sprintf("%s (%s)", langLabel, cleanTitle)
		}
	case cleanTitle != "":
		base = cleanTitle
	case langLabel != "":
		base = langLabel
	default:
		base = fmt.Sprintf("Pista %d", trackOrder+1)
	}

	techParts := make([]string, 0, 2)
	if c := strings.ToUpper(strings.TrimSpace(codec)); c != "" {
		techParts = append(techParts, c)
	}
	if ch := formatChannels(channels); ch != "" {
		techParts = append(techParts, ch)
	}
	if len(techParts) > 0 {
		tech := strings.Join(techParts, " ")
		if !strings.Contains(strings.ToLower(base), strings.ToLower(tech)) {
			return base + " · " + tech
		}
	}
	return base
}

func preferencesToMap(raw any) map[string]any {
	if m, ok := raw.(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}

// extractPreferredAudioLanguage resolves preferred audio language with precedence:
// 1) ?preferred_audio_language= query param
// 2) active profile's preferences.audio_language
// 3) default "es"
func extractPreferredAudioLanguage(r *http.Request, profilePrefs map[string]any) string {
	if r != nil {
		if q := strings.TrimSpace(r.URL.Query().Get("preferred_audio_language")); q != "" {
			if norm := normalizeLanguageCode(q, ""); norm != "" {
				return norm
			}
		}
	}
	if profilePrefs != nil {
		if raw, ok := profilePrefs["audio_language"].(string); ok && strings.TrimSpace(raw) != "" {
			if norm := normalizeLanguageCode(raw, ""); norm != "" {
				return norm
			}
		}
	}
	return "es"
}

func parseOptionalIntQuery(r *http.Request, key string) *int {
	if r == nil {
		return nil
	}
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

func extractRawAudioTracks(meta map[string]any) []scanner.TrackInfo {
	if meta == nil {
		return nil
	}
	raw, ok := meta["AudioTracks"]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case []scanner.TrackInfo:
		out := make([]scanner.TrackInfo, len(typed))
		copy(out, typed)
		return out
	case []any:
		out := make([]scanner.TrackInfo, 0, len(typed))
		for i, entry := range typed {
			m, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			idx := metadataInt(m, "index")
			if idx == 0 && i > 0 {
				idx = i + 1
			}
			isDef := false
			if d, ok := m["is_default"].(bool); ok {
				isDef = d
			}
			out = append(out, scanner.TrackInfo{
				Index:     idx,
				Codec:     metadataString(m, "codec"),
				Language:  metadataString(m, "language"),
				Title:     metadataString(m, "title"),
				Channels:  metadataInt(m, "channels"),
				IsDefault: isDef,
			})
		}
		return out
	default:
		return nil
	}
}

// resolveAudioSelection builds enriched AudioTrackDTO entries from metadata and picks
// the active track using explicit user selection first, then preferred language (default "es"),
// then container default / first track.
func resolveAudioSelection(meta map[string]any, requestedStreamIndex *int, requestedTrackOrder *int, preferredLang string) AudioSelectionResult {
	pref := normalizeLanguageCode(preferredLang, "")
	if pref == "" {
		pref = "es"
	}

	rawTracks := extractRawAudioTracks(meta)
	if len(rawTracks) == 0 {
		return AudioSelectionResult{
			Tracks:            []AudioTrackDTO{},
			PreferredLanguage: pref,
			HasMultiple:       false,
		}
	}

	tracks := make([]AudioTrackDTO, 0, len(rawTracks))
	anyMarkedDefault := false
	for _, rt := range rawTracks {
		if rt.IsDefault {
			anyMarkedDefault = true
			break
		}
	}

	for order, rt := range rawTracks {
		rawLang := strings.TrimSpace(rt.Language)
		if rawLang == "" {
			rawLang = "und"
		}
		normCode := normalizeLanguageCode(rawLang, rt.Title)
		var langCodePtr *string
		if normCode != "" {
			c := normCode
			langCodePtr = &c
		}
		isDef := rt.IsDefault
		if !anyMarkedDefault && order == 0 {
			isDef = true
		}

		tracks = append(tracks, AudioTrackDTO{
			Index:        rt.Index,
			TrackOrder:   order,
			DisplayTitle: formatAudioDisplayTitle(order, rt.Title, normCode, rawLang, rt.Codec, rt.Channels),
			Title:        strings.TrimSpace(rt.Title),
			Language:     rawLang,
			LanguageCode: langCodePtr,
			Codec:        strings.TrimSpace(rt.Codec),
			Channels:     rt.Channels,
			IsDefault:    isDef,
			IsSelected:   false,
		})
	}

	selectedIdx := -1
	explicit := false

	// 1. Explicit audio_stream_index (real ffprobe stream index)
	if requestedStreamIndex != nil {
		for i := range tracks {
			if tracks[i].Index == *requestedStreamIndex {
				selectedIdx = i
				explicit = true
				break
			}
		}
	}

	// 2. Explicit audio_track_order (0-based audio-only index)
	if selectedIdx == -1 && requestedTrackOrder != nil {
		if *requestedTrackOrder >= 0 && *requestedTrackOrder < len(tracks) {
			selectedIdx = *requestedTrackOrder
			explicit = true
		}
	}

	// 3. Preferred language match (preferring Latino variant when multiple Spanish tracks exist)
	if selectedIdx == -1 {
		firstLangMatch := -1
		for i := range tracks {
			if tracks[i].LanguageCode != nil && *tracks[i].LanguageCode == pref {
				if firstLangMatch == -1 {
					firstLangMatch = i
				}
				if pref == "es" && isLatinSpanishTrack(tracks[i].Language, tracks[i].Title) {
					selectedIdx = i
					break
				}
			}
		}
		if selectedIdx == -1 && firstLangMatch != -1 {
			selectedIdx = firstLangMatch
		}
	}

	// 4. Container default or first audio track
	if selectedIdx == -1 {
		for i := range tracks {
			if tracks[i].IsDefault {
				selectedIdx = i
				break
			}
		}
	}
	if selectedIdx == -1 {
		selectedIdx = 0
	}

	tracks[selectedIdx].IsSelected = true
	selCopy := tracks[selectedIdx]
	streamIdx := selCopy.Index
	trackOrder := selCopy.TrackOrder

	return AudioSelectionResult{
		Tracks:              tracks,
		Selected:            &selCopy,
		SelectedStreamIndex: &streamIdx,
		SelectedTrackOrder:  &trackOrder,
		PreferredLanguage:   pref,
		HasMultiple:         len(tracks) > 1,
		ExplicitlyRequested: explicit,
	}
}
