package scanner

import (
	"regexp"
	"testing"
)

func TestDeterministicID(t *testing.T) {
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)

	id1 := DeterministicID("movies/Inception (2010)/Inception (2010).mp4")
	id2 := DeterministicID(" /movies/Inception (2010)/Inception (2010).mp4 ")
	id3 := DeterministicID("movies/Interstellar (2014)/Interstellar (2014).mp4")

	if !hex32.MatchString(id1) {
		t.Fatalf("expected 32-char lowercase hex ID, got %q", id1)
	}
	if id1 != id2 {
		t.Fatalf("expected identical IDs for equivalent keys, got %q vs %q", id1, id2)
	}
	if id1 == id3 {
		t.Fatalf("expected distinct IDs for different keys, got %q", id1)
	}
}

func TestParseKey(t *testing.T) {
	tests := []struct {
		name             string
		key              string
		wantType         string
		wantAdult        bool
		wantTitle        string
		wantYear         int
		wantSeason       int
		wantEpisode      int
		wantEpisodeTitle string
		wantExt          string
		wantVideo        bool
		wantSubtitle     bool
		wantSubLang      string
	}{
		{
			name:      "structured movie folder",
			key:       "movies/Inception (2010)/Inception (2010).mp4",
			wantType:  "Movie",
			wantTitle: "Inception",
			wantYear:  2010,
			wantExt:   "mp4",
			wantVideo: true,
		},
		{
			name:             "structured show with episode title",
			key:              "shows/Breaking Bad (2008)/Season 01/Breaking Bad - S01E02 - Cat's in the Bag.mkv",
			wantType:         "Series",
			wantTitle:        "Breaking Bad",
			wantYear:         2008,
			wantSeason:       1,
			wantEpisode:      2,
			wantEpisodeTitle: "Cat's in the Bag",
			wantExt:          "mkv",
			wantVideo:        true,
		},
		{
			name:        "structured show without episode title",
			key:         "shows/Dark (2017)/Season 02/Dark - S02E05.webm",
			wantType:    "Series",
			wantTitle:   "Dark",
			wantYear:    2017,
			wantSeason:  2,
			wantEpisode: 5,
			wantExt:     "webm",
			wantVideo:   true,
		},
		{
			name:      "loose movie filename with dots and quality",
			key:       "Inception.2010.1080p.mp4",
			wantType:  "Movie",
			wantTitle: "Inception",
			wantYear:  2010,
			wantExt:   "mp4",
			wantVideo: true,
		},
		{
			name:        "loose series filename with dots",
			key:         "Breaking.Bad.S01E02.mkv",
			wantType:    "Series",
			wantTitle:   "Breaking Bad",
			wantSeason:  1,
			wantEpisode: 2,
			wantExt:     "mkv",
			wantVideo:   true,
		},
		{
			name:         "spanish vtt subtitle",
			key:          "movies/Inception (2010)/Inception (2010).es.vtt",
			wantType:     "Movie",
			wantTitle:    "Inception",
			wantYear:     2010,
			wantExt:      "vtt",
			wantSubtitle: true,
			wantSubLang:  "es",
		},
		{
			name:         "english srt subtitle",
			key:          "shows/Dark (2017)/Season 01/Dark - S01E01.en.srt",
			wantType:     "Series",
			wantTitle:    "Dark",
			wantYear:     2017,
			wantSeason:   1,
			wantEpisode:  1,
			wantExt:      "srt",
			wantSubtitle: true,
			wantSubLang:  "en",
		},
		{
			name:      "structured adult folder",
			key:       "adult/Midnight Show (2025)/Midnight Show (2025).mp4",
			wantType:  "Movie",
			wantAdult: true,
			wantTitle: "Midnight Show",
			wantYear:  2025,
			wantExt:   "mp4",
			wantVideo: true,
		},
		{
			name:             "structured show with spanish chapter name",
			key:              "shows/Los Tres Chiflados (2026)/Temporada 1/Capitulo 03 - Pastelazos.mp4",
			wantType:         "Series",
			wantTitle:        "Los Tres Chiflados",
			wantYear:         2026,
			wantSeason:       1,
			wantEpisode:      3,
			wantEpisodeTitle: "Pastelazos",
			wantExt:          "mp4",
			wantVideo:        true,
		},
		{
			name:             "structured show with leading number",
			key:              "shows/Los Tres Chiflados (2026)/Season 01/02 - Segundo Capitulo.mkv",
			wantType:         "Series",
			wantTitle:        "Los Tres Chiflados",
			wantYear:         2026,
			wantSeason:       1,
			wantEpisode:      2,
			wantEpisodeTitle: "Segundo Capitulo",
			wantExt:          "mkv",
			wantVideo:        true,
		},
		{
			name:      "hls manifest treated as video",
			key:       "movies/Dune (2021)/master.m3u8",
			wantType:  "Movie",
			wantTitle: "Dune",
			wantYear:  2021,
			wantExt:   "m3u8",
			wantVideo: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseKey(tt.key)
			if len(got.ItemID) != 32 {
				t.Fatalf("expected 32-char ItemID, got %q", got.ItemID)
			}
			if got.MediaType != tt.wantType {
				t.Errorf("MediaType = %q, want %q", got.MediaType, tt.wantType)
			}
			if got.IsAdult != tt.wantAdult {
				t.Errorf("IsAdult = %v, want %v", got.IsAdult, tt.wantAdult)
			}
			if got.Title != tt.wantTitle {
				t.Errorf("Title = %q, want %q", got.Title, tt.wantTitle)
			}
			if got.Year != tt.wantYear {
				t.Errorf("Year = %d, want %d", got.Year, tt.wantYear)
			}
			if got.Season != tt.wantSeason {
				t.Errorf("Season = %d, want %d", got.Season, tt.wantSeason)
			}
			if got.Episode != tt.wantEpisode {
				t.Errorf("Episode = %d, want %d", got.Episode, tt.wantEpisode)
			}
			if got.EpisodeTitle != tt.wantEpisodeTitle {
				t.Errorf("EpisodeTitle = %q, want %q", got.EpisodeTitle, tt.wantEpisodeTitle)
			}
			if got.Extension != tt.wantExt {
				t.Errorf("Extension = %q, want %q", got.Extension, tt.wantExt)
			}
			if got.IsVideo != tt.wantVideo {
				t.Errorf("IsVideo = %v, want %v", got.IsVideo, tt.wantVideo)
			}
			if got.IsSubtitle != tt.wantSubtitle {
				t.Errorf("IsSubtitle = %v, want %v", got.IsSubtitle, tt.wantSubtitle)
			}
			if got.SubtitleLang != tt.wantSubLang {
				t.Errorf("SubtitleLang = %q, want %q", got.SubtitleLang, tt.wantSubLang)
			}
		})
	}
}
