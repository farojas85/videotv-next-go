package scanner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTMDBClient_Lookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		lang := r.URL.Query().Get("language")
		query := r.URL.Query().Get("query")

		switch r.URL.Path {
		case "/search/movie":
			if query == "Unknown Film" {
				_, _ = w.Write([]byte(`{"results":[]}`))
				return
			}
			if query == "Fallback Film" {
				_, _ = w.Write([]byte(`{"results":[{"id":202,"title":"Fallback Film","release_date":"2020-05-01","poster_path":"/fb.jpg","backdrop_path":"/fbb.jpg","vote_average":7.4}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"id":27205,"title":"El Origen","release_date":"2010-07-16","poster_path":"/poster.jpg","backdrop_path":"/backdrop.jpg","vote_average":8.4}]}`))
		case "/movie/27205":
			_, _ = w.Write([]byte(`{
				"id": 27205,
				"title": "El Origen",
				"overview": "Un ladrón que roba secretos corporativos mediante sueños.",
				"release_date": "2010-07-16",
				"poster_path": "/poster.jpg",
				"backdrop_path": "/backdrop.jpg",
				"vote_average": 8.4,
				"genres": [{"id": 28, "name": "Acción"}, {"id": 878, "name": "Ciencia Ficción"}]
			}`))
		case "/movie/202":
			if lang == "es-MX" {
				_, _ = w.Write([]byte(`{
					"id": 202,
					"title": "Fallback Film",
					"overview": "",
					"release_date": "2020-05-01",
					"poster_path": "/fb.jpg",
					"backdrop_path": "/fbb.jpg",
					"vote_average": 7.4,
					"genres": [{"id": 18, "name": "Drama"}]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"id": 202,
				"title": "Fallback Film",
				"overview": "English fallback overview.",
				"release_date": "2020-05-01",
				"genres": [{"id": 18, "name": "Drama"}]
			}`))
		case "/search/tv":
			_, _ = w.Write([]byte(`{"results":[{"id":1396,"name":"Breaking Bad","first_air_date":"2008-01-20","poster_path":"/bb.jpg","backdrop_path":"/bbb.jpg","vote_average":8.9}]}`))
		case "/tv/1396":
			_, _ = w.Write([]byte(`{
				"id": 1396,
				"name": "Breaking Bad",
				"overview": "Un profesor de química se convierte en fabricante de metanfetamina.",
				"first_air_date": "2008-01-20",
				"poster_path": "/bb.jpg",
				"backdrop_path": "/bbb.jpg",
				"vote_average": 8.9,
				"genres": [{"id": 18, "name": "Drama"}, {"id": 80, "name": "Crimen"}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &TMDBClient{
		APIKey:       "test-key",
		Language:     "es-MX",
		BaseURL:      srv.URL,
		ImageBaseURL: "https://image.tmdb.org/t/p",
		HTTPClient:   srv.Client(),
	}

	t.Run("movie match", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil {
			t.Fatal("expected metadata, got nil")
		}
		if meta.TMDBID != 27205 || meta.Title != "El Origen" || meta.Year != 2010 {
			t.Fatalf("unexpected metadata: %+v", meta)
		}
		if len(meta.Genres) != 2 || meta.Genres[0] != "Acción" {
			t.Fatalf("unexpected genres: %v", meta.Genres)
		}
		if meta.PrimaryImageURL != "https://image.tmdb.org/t/p/w500/poster.jpg" {
			t.Fatalf("unexpected PrimaryImageURL: %s", meta.PrimaryImageURL)
		}
		if meta.BackdropImageURL != "https://image.tmdb.org/t/p/w1280/backdrop.jpg" {
			t.Fatalf("unexpected BackdropImageURL: %s", meta.BackdropImageURL)
		}
	})

	t.Run("series match", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Series", "Breaking Bad", 2008)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil || meta.TMDBID != 1396 || meta.Year != 2008 {
			t.Fatalf("unexpected series metadata: %+v", meta)
		}
	})

	t.Run("spanish to english overview fallback", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Fallback Film", 2020)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil || meta.Overview != "English fallback overview." {
			t.Fatalf("expected English fallback overview, got %+v", meta)
		}
	})

	t.Run("no results returns nil", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Unknown Film", 2025)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta != nil {
			t.Fatalf("expected nil metadata, got %+v", meta)
		}
	})

	t.Run("empty api key returns nil", func(t *testing.T) {
		noKey := &TMDBClient{APIKey: "", BaseURL: srv.URL}
		meta, err := noKey.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err != nil || meta != nil {
			t.Fatalf("expected (nil, nil), got (%+v, %v)", meta, err)
		}
	})

	t.Run("transport error never leaks API key", func(t *testing.T) {
		secretKey := "SUPER_SECRET_TMDB_KEY_987654"
		broken := &TMDBClient{
			APIKey:  secretKey,
			BaseURL: "http://127.0.0.1:1",
		}
		_, err := broken.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err == nil {
			t.Fatal("expected transport error")
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("TMDB transport error leaked API key: %v", err)
		}
	})
}
