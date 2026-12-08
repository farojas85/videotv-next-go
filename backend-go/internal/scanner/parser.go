package scanner

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	videoExtensions = map[string]bool{
		"mp4":  true,
		"mkv":  true,
		"webm": true,
		"mov":  true,
		"avi":  true,
		"m3u8": true,
	}

	subtitleExtensions = map[string]bool{
		"srt": true,
		"vtt": true,
	}

	parenYearRegex    = regexp.MustCompile(`^(.*?)\s*\(((?:19|20)\d{2})\)\s*$`)
	looseYearRegex    = regexp.MustCompile(`(?:^|[\s._(\-])((?:19|20)\d{2})(?:$|[\s._)\-])`)
	seasonEpRegex     = regexp.MustCompile(`(?i)\bS(\d{1,2})E(\d{1,3})\b`)
	altSeasonEpRegex  = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{1,3})\b`)
	epWordRegex       = regexp.MustCompile(`(?i)\b(?:cap[ií]tulo|cap|episodio|ep)\.?\s*(\d{1,3})\b`)
	leadingNumRegex   = regexp.MustCompile(`^(\d{1,3})(?:[\s.\-_]+(.*))?$`)
	seasonFolderRegex = regexp.MustCompile(`(?i)^(?:season|temporada|temp|t)\s*(\d{1,2})$`)
	subLangRegex      = regexp.MustCompile(`\.([a-zA-Z]{2,3}(?:-[a-zA-Z]{2})?)$`)
	multiSpaceRegex   = regexp.MustCompile(`\s+`)
)

type ParsedMedia struct {
	ItemID       string
	Key          string
	MediaType    string
	IsAdult      bool
	SeriesFolder string
	Title        string
	Year         int
	Season       int
	Episode      int
	EpisodeTitle string
	Extension    string
	IsVideo      bool
	IsSubtitle   bool
	SubtitleLang string
}

// DeterministicID returns a 32-character lowercase hex identifier derived from
// the SHA-256 hash of the trimmed key (first 16 bytes).
func DeterministicID(key string) string {
	normalized := strings.TrimPrefix(strings.TrimSpace(key), "/")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:16])
}

// ParseKey extracts structured media metadata from an R2 object key.
func ParseKey(key string) ParsedMedia {
	trimmed := strings.TrimPrefix(strings.TrimSpace(key), "/")
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(trimmed)), ".")
	base := path.Base(trimmed)
	stem := base
	if ext != "" {
		stem = strings.TrimSuffix(base, path.Ext(base))
	}

	pm := ParsedMedia{
		ItemID:     DeterministicID(trimmed),
		Key:        trimmed,
		MediaType:  "Movie",
		Extension:  ext,
		IsVideo:    videoExtensions[ext],
		IsSubtitle: subtitleExtensions[ext],
	}

	if pm.IsSubtitle {
		if m := subLangRegex.FindStringSubmatchIndex(stem); m != nil {
			pm.SubtitleLang = strings.ToLower(stem[m[2]:m[3]])
			stem = stem[:m[0]]
		}
	}

	parts := strings.Split(trimmed, "/")

	// Check structured folder conventions first.
	if len(parts) >= 2 && (strings.EqualFold(parts[0], "adult") || strings.EqualFold(parts[0], "adulto") || strings.EqualFold(parts[0], "adultos") || strings.EqualFold(parts[0], "xxx")) {
		pm.MediaType = "Movie"
		pm.IsAdult = true
		source := stem
		if len(parts) >= 3 {
			source = parts[1]
		}
		pm.Title, pm.Year = parseTitleAndYear(source)
		if pm.Year == 0 {
			_, pm.Year = parseTitleAndYear(stem)
		}
		return pm
	}

	if len(parts) >= 2 && strings.EqualFold(parts[0], "movies") {
		pm.MediaType = "Movie"
		source := stem
		if len(parts) >= 3 {
			source = parts[1]
		}
		pm.Title, pm.Year = parseTitleAndYear(source)
		if pm.Year == 0 {
			_, pm.Year = parseTitleAndYear(stem)
		}
		return pm
	}

	if len(parts) >= 2 && (strings.EqualFold(parts[0], "shows") || strings.EqualFold(parts[0], "series") || strings.EqualFold(parts[0], "tv")) {
		pm.MediaType = "Series"
		if len(parts) >= 3 {
			pm.SeriesFolder = strings.TrimSpace(parts[1])
			pm.Title, pm.Year = parseTitleAndYear(parts[1])
		}
		if len(parts) >= 4 {
			if sm := seasonFolderRegex.FindStringSubmatch(parts[2]); sm != nil {
				pm.Season, _ = strconv.Atoi(sm[1])
			}
		}
		parseEpisodeStem(stem, &pm, true)
		if pm.Season == 0 && pm.Episode > 0 {
			pm.Season = 1
		}
		if pm.Title == "" {
			pm.Title, _ = parseTitleAndYear(stem)
		}
		return pm
	}

	// Loose filename fallback.
	if seasonEpRegex.MatchString(stem) || altSeasonEpRegex.MatchString(stem) {
		pm.MediaType = "Series"
		parseEpisodeStem(stem, &pm, false)
		return pm
	}

	pm.MediaType = "Movie"
	pm.Title, pm.Year = parseTitleAndYear(stem)
	return pm
}

func parseEpisodeStem(stem string, pm *ParsedMedia, inShowFolder bool) {
	loc := seasonEpRegex.FindStringSubmatchIndex(stem)
	if loc == nil {
		loc = altSeasonEpRegex.FindStringSubmatchIndex(stem)
	}
	if loc != nil {
		if s, err := strconv.Atoi(stem[loc[2]:loc[3]]); err == nil {
			pm.Season = s
		}
		if e, err := strconv.Atoi(stem[loc[4]:loc[5]]); err == nil {
			pm.Episode = e
		}

		before := strings.TrimSpace(strings.TrimRight(stem[:loc[0]], " -._"))
		after := strings.TrimSpace(strings.TrimLeft(stem[loc[1]:], " -._"))

		if pm.Title == "" && before != "" {
			t, y := parseTitleAndYear(before)
			pm.Title = t
			if pm.Year == 0 && y > 0 {
				pm.Year = y
			}
		}

		if after != "" {
			if strings.Contains(stem, " - ") {
				pm.EpisodeTitle = cleanTitle(after)
			} else if !isQualityOnly(after) {
				pm.EpisodeTitle = cleanTitle(after)
			}
		}
		return
	}

	if inShowFolder {
		if m := epWordRegex.FindStringSubmatchIndex(stem); m != nil {
			if e, err := strconv.Atoi(stem[m[2]:m[3]]); err == nil {
				pm.Episode = e
			}
			after := strings.TrimSpace(strings.TrimLeft(stem[m[1]:], " -._:"))
			if after != "" && !isQualityOnly(after) {
				pm.EpisodeTitle = cleanTitle(after)
			}
			return
		}
		if m := leadingNumRegex.FindStringSubmatch(strings.TrimSpace(stem)); m != nil {
			if e, err := strconv.Atoi(m[1]); err == nil && e > 0 {
				pm.Episode = e
			}
			after := strings.TrimSpace(m[2])
			if after != "" && !isQualityOnly(after) {
				pm.EpisodeTitle = cleanTitle(after)
			}
			return
		}
		if pm.EpisodeTitle == "" && strings.TrimSpace(stem) != "" {
			pm.EpisodeTitle = cleanTitle(stem)
		}
	}

	if pm.Title == "" {
		pm.Title, pm.Year = parseTitleAndYear(stem)
	}
}

func parseTitleAndYear(raw string) (string, int) {
	s := strings.TrimSpace(raw)
	if m := parenYearRegex.FindStringSubmatch(s); m != nil {
		year, _ := strconv.Atoi(m[2])
		return cleanTitle(m[1]), year
	}

	if loc := looseYearRegex.FindStringSubmatchIndex(s); loc != nil {
		year, _ := strconv.Atoi(s[loc[2]:loc[3]])
		titlePart := strings.TrimSpace(s[:loc[0]])
		if titlePart != "" {
			return cleanTitle(titlePart), year
		}
		return cleanTitle(s), year
	}

	return cleanTitle(s), 0
}

func cleanTitle(s string) string {
	replacer := strings.NewReplacer(".", " ", "_", " ")
	cleaned := replacer.Replace(s)
	cleaned = multiSpaceRegex.ReplaceAllString(cleaned, " ")
	cleaned = strings.Trim(cleaned, " -")
	return cleaned
}

func isQualityOnly(s string) bool {
	lower := strings.ToLower(s)
	tokens := []string{"1080p", "720p", "2160p", "4k", "x264", "x265", "h264", "h265", "web-dl", "webrip", "bluray", "hdr"}
	for _, tok := range tokens {
		if strings.HasPrefix(lower, tok) {
			return true
		}
	}
	return false
}
