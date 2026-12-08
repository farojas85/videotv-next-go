package scanner

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestCascadeProvider_Lookup(t *testing.T) {
	t.Run("stops early when primary provider returns complete metadata", func(t *testing.T) {
		omdbCalled := false
		tmdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				return &TMDBMetadata{
					TMDBID:           27205,
					Title:            "El Origen",
					Overview:         "Sinopsis completa.",
					Year:             2010,
					Rating:           "PG-13",
					VoteAverage:      8.4,
					Genres:           []string{"Acción"},
					PrimaryImageURL:  "https://image.tmdb.org/t/p/w500/p.jpg",
					BackdropImageURL: "https://image.tmdb.org/t/p/w1280/b.jpg",
				}, nil
			},
		}
		omdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				omdbCalled = true
				return &TMDBMetadata{Overview: "Should not be called"}, nil
			},
		}

		cascade := NewCascadeProvider(
			NamedProvider{Name: "tmdb", Provider: tmdb},
			NamedProvider{Name: "omdb", Provider: omdb},
		)

		meta, err := cascade.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if omdbCalled {
			t.Fatal("expected cascade to stop early without calling OMDb")
		}
		if !reflect.DeepEqual(meta.Sources, []string{"tmdb"}) {
			t.Errorf("Sources = %v, want [tmdb]", meta.Sources)
		}
	})

	t.Run("merges missing fields from secondary provider without overwriting primary", func(t *testing.T) {
		tmdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				return &TMDBMetadata{
					TMDBID:           999,
					Title:            "Película Parcial",
					Year:             2022,
					PrimaryImageURL:  "https://image.tmdb.org/t/p/w500/partial.jpg",
					BackdropImageURL: "https://image.tmdb.org/t/p/w1280/partial-bg.jpg",
				}, nil
			},
		}
		omdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				return &TMDBMetadata{
					Title:           "Partial Movie English",
					Overview:        "Filled by OMDb.",
					Year:            2021,
					Rating:          "R",
					Genres:          []string{"Drama", "Thriller"},
					PrimaryImageURL: "https://omdb.example/poster.jpg",
					IMDbID:          "tt1234567",
					VoteAverage:     7.9,
				}, nil
			},
		}

		cascade := NewCascadeProvider(
			NamedProvider{Name: "tmdb", Provider: tmdb},
			NamedProvider{Name: "omdb", Provider: omdb},
		)

		meta, err := cascade.Lookup(context.Background(), "Movie", "Partial Movie", 2022)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta.Title != "Película Parcial" || meta.Year != 2022 {
			t.Errorf("primary fields were overwritten: title=%q year=%d", meta.Title, meta.Year)
		}
		if meta.PrimaryImageURL != "https://image.tmdb.org/t/p/w500/partial.jpg" {
			t.Errorf("primary image overwritten: %s", meta.PrimaryImageURL)
		}
		if meta.Overview != "Filled by OMDb." || meta.Rating != "R" || meta.IMDbID != "tt1234567" || meta.VoteAverage != 7.9 {
			t.Errorf("missing OMDb fields: %+v", meta)
		}
		if !reflect.DeepEqual(meta.Genres, []string{"Drama", "Thriller"}) {
			t.Errorf("Genres = %v, want [Drama Thriller]", meta.Genres)
		}
		if !reflect.DeepEqual(meta.Sources, []string{"tmdb", "omdb"}) {
			t.Errorf("Sources = %v, want [tmdb omdb]", meta.Sources)
		}
	})

	t.Run("continues past provider error and records warning", func(t *testing.T) {
		tmdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				return nil, errors.New("tmdb 503")
			},
		}
		omdb := &mockTMDB{
			fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
				return &TMDBMetadata{
					Title:           "Fallback Movie",
					Overview:        "Resolved after TMDB outage.",
					Genres:          []string{"Comedy"},
					Rating:          "PG",
					PrimaryImageURL: "https://omdb.example/fb.jpg",
					IMDbID:          "tt7654321",
				}, nil
			},
		}

		cascade := NewCascadeProvider(
			NamedProvider{Name: "tmdb", Provider: tmdb},
			NamedProvider{Name: "omdb", Provider: omdb},
		)

		meta, err := cascade.Lookup(context.Background(), "Movie", "Fallback Movie", 2020)
		if err != nil {
			t.Fatalf("expected non-fatal fallback, got error: %v", err)
		}
		if meta == nil || meta.Overview != "Resolved after TMDB outage." {
			t.Fatalf("unexpected fallback metadata: %+v", meta)
		}
		if !reflect.DeepEqual(meta.Sources, []string{"omdb"}) {
			t.Errorf("Sources = %v, want [omdb]", meta.Sources)
		}
		if len(meta.Warnings) != 1 {
			t.Errorf("expected 1 warning, got %v", meta.Warnings)
		}
	})

	t.Run("all providers miss returns nil", func(t *testing.T) {
		cascade := NewCascadeProvider(
			NamedProvider{Name: "tmdb", Provider: &mockTMDB{}},
			NamedProvider{Name: "omdb", Provider: &mockTMDB{}},
		)
		meta, err := cascade.Lookup(context.Background(), "Movie", "Unknown", 2025)
		if err != nil || meta != nil {
			t.Fatalf("expected (nil, nil), got (%+v, %v)", meta, err)
		}
	})
}
