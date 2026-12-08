package handlers

import "testing"

func TestCollapseSeriesCatalog_GroupsEpisodesIntoOneCard(t *testing.T) {
	y := 2026
	overview := "Comedia clásica"
	poster := "https://image.tmdb.org/t/p/w500/stooges.jpg"

	items := []MediaItem{
		{
			JellyfinItemID: "ep2",
			Title:          "Los Tres Chiflados",
			Year:           &y,
			Type:           "Series",
			Metadata: map[string]any{
				"Path":         "shows/Los Tres Chiflados (2026)/Season 01/Los Tres Chiflados - S01E02 - Segundo.mp4",
				"Season":       float64(1),
				"Episode":      float64(2),
				"EpisodeTitle": "Segundo",
			},
		},
		{
			JellyfinItemID:  "ep1",
			Title:           "Los Tres Chiflados",
			Overview:        &overview,
			PrimaryImageURL: &poster,
			Year:            &y,
			Type:            "Series",
			Metadata: map[string]any{
				"Path":         "shows/Los Tres Chiflados (2026)/Season 01/Los Tres Chiflados - S01E01 - Primero.mp4",
				"Season":       float64(1),
				"Episode":      float64(1),
				"EpisodeTitle": "Primero",
			},
		},
		{
			JellyfinItemID: "ep3",
			Title:          "Los Tres Chiflados",
			Year:           &y,
			Type:           "Series",
			Metadata: map[string]any{
				"Path":         "shows/Los Tres Chiflados (2026)/Season 02/Los Tres Chiflados - S02E01 - Nueva Temp.mp4",
				"Season":       float64(2),
				"Episode":      float64(1),
				"EpisodeTitle": "Nueva Temp",
			},
		},
		{
			JellyfinItemID: "mov1",
			Title:          "Shaolin Soccer",
			Type:           "Movie",
			Metadata: map[string]any{
				"Path": "movies/Shaolin Soccer (2001)/Shaolin Soccer (2001).mkv",
			},
		},
	}

	collapsed := collapseSeriesCatalog(items)
	if len(collapsed) != 2 {
		t.Fatalf("expected 2 cards (1 series + 1 movie), got %d", len(collapsed))
	}

	seriesCard := collapsed[0]
	if seriesCard.JellyfinItemID != "ep1" {
		t.Fatalf("expected representative item to be S01E01 (ep1), got %s", seriesCard.JellyfinItemID)
	}
	if seriesCard.EpisodesCount != 3 || seriesCard.SeasonsCount != 2 {
		t.Fatalf("expected 3 episodes across 2 seasons, got %d eps / %d seasons", seriesCard.EpisodesCount, seriesCard.SeasonsCount)
	}
	if seriesCard.Overview == nil || *seriesCard.Overview != overview {
		t.Fatalf("expected merged overview, got %v", seriesCard.Overview)
	}
}

func TestBuildSortedEpisodes_OrdersSeasonsAndAssignsFallbackNumbers(t *testing.T) {
	items := []MediaItem{
		{
			JellyfinItemID: "b",
			Title:          "Los Tres Chiflados",
			Type:           "Series",
			Metadata: map[string]any{
				"Path": "shows/Los Tres Chiflados (2026)/Season 01/Capitulo B.mp4",
			},
		},
		{
			JellyfinItemID: "a",
			Title:          "Los Tres Chiflados",
			Type:           "Series",
			Metadata: map[string]any{
				"Path": "shows/Los Tres Chiflados (2026)/Season 01/Capitulo A.mp4",
			},
		},
		{
			JellyfinItemID: "ep1",
			Title:          "Los Tres Chiflados",
			Type:           "Series",
			Metadata: map[string]any{
				"Path":         "shows/Los Tres Chiflados (2026)/Season 01/Los Tres Chiflados - S01E01 - Intro.mp4",
				"Season":       float64(1),
				"Episode":      float64(1),
				"EpisodeTitle": "Intro",
			},
		},
	}

	eps := buildSortedEpisodes(items)
	if len(eps) != 3 {
		t.Fatalf("expected 3 episodes, got %d", len(eps))
	}
	if eps[0].JellyfinItemID != "ep1" || eps[0].Episode != 1 || eps[0].Title != "Intro" {
		t.Fatalf("unexpected first episode: %+v", eps[0])
	}
	if eps[1].JellyfinItemID != "a" || eps[1].Episode != 2 {
		t.Fatalf("unexpected second episode: %+v", eps[1])
	}
	if eps[2].JellyfinItemID != "b" || eps[2].Episode != 3 {
		t.Fatalf("unexpected third episode: %+v", eps[2])
	}
}
