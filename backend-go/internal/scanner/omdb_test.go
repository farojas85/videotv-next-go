package scanner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestOMDBClient_Lookup(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		title := q.Get("t")
		mediaType := q.Get("type")
		year := q.Get("y")

		switch {
		case title == "Inception" && mediaType == "movie" && year == "2010" && q.Get("plot") == "full":
			_, _ = w.Write([]byte(`{
				"Response": "True",
				"Title": "Inception",
				"Year": "2010",
				"Rated": "PG-13",
				"Genre": "Action, Adventure, Sci-Fi",
				"Plot": "A thief who steals corporate secrets through dream-sharing technology.",
				"Poster": "https://m.media-amazon.com/images/inception.jpg",
				"imdbRating": "8.8",
				"imdbID": "tt1375666"
			}`))
		case title == "Breaking Bad" && mediaType == "series":
			_, _ = w.Write([]byte(`{
				"Response": "True",
				"Title": "Breaking Bad",
				"Year": "2008–2013",
				"Rated": "TV-MA",
				"Genre": "Crime, Drama, Thriller",
				"Plot": "A chemistry teacher diagnosed with cancer turns to manufacturing meth.",
				"Poster": "https://m.media-amazon.com/images/bb.jpg",
				"imdbRating": "9.5",
				"imdbID": "tt0903747"
			}`))
		case title == "Sparse Film":
			_, _ = w.Write([]byte(`{
				"Response": "True",
				"Title": "Sparse Film",
				"Year": "N/A",
				"Rated": "N/A",
				"Genre": "N/A",
				"Plot": "N/A",
				"Poster": "N/A",
				"imdbRating": "N/A",
				"imdbID": "N/A"
			}`))
		case title == "Missing Film":
			_, _ = w.Write([]byte(`{"Response":"False","Error":"Movie not found!"}`))
		case title == "Server Error":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &OMDBClient{
		APIKey:     "test-omdb-key",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	}

	t.Run("movie match", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil {
			t.Fatal("expected metadata, got nil")
		}
		if meta.Source != "omdb" || meta.IMDbID != "tt1375666" || meta.Title != "Inception" || meta.Year != 2010 {
			t.Fatalf("unexpected core fields: %+v", meta)
		}
		if meta.Rating != "PG-13" || meta.VoteAverage != 8.8 {
			t.Errorf("unexpected rating/vote: %q / %v", meta.Rating, meta.VoteAverage)
		}
		wantGenres := []string{"Action", "Adventure", "Sci-Fi"}
		if !reflect.DeepEqual(meta.Genres, wantGenres) {
			t.Errorf("Genres = %v, want %v", meta.Genres, wantGenres)
		}
		if meta.Overview != "A thief who steals corporate secrets through dream-sharing technology." {
			t.Errorf("unexpected overview: %q", meta.Overview)
		}
		if meta.PrimaryImageURL != "https://m.media-amazon.com/images/inception.jpg" {
			t.Errorf("unexpected poster: %q", meta.PrimaryImageURL)
		}
	})

	t.Run("series match parses leading year", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Series", "Breaking Bad", 0)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil || meta.Year != 2008 || meta.Rating != "TV-MA" || meta.IMDbID != "tt0903747" {
			t.Fatalf("unexpected series metadata: %+v", meta)
		}
	})

	t.Run("N/A values are filtered out", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Sparse Film", 2021)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if meta == nil {
			t.Fatal("expected metadata, got nil")
		}
		if meta.Overview != "" || meta.Rating != "" || meta.PrimaryImageURL != "" || meta.IMDbID != "" {
			t.Errorf("expected N/A fields cleared, got %+v", meta)
		}
		if len(meta.Genres) != 0 || meta.VoteAverage != 0 {
			t.Errorf("expected empty genres and zero vote, got %+v", meta)
		}
		if meta.Year != 2021 {
			t.Errorf("expected fallback to input year 2021, got %d", meta.Year)
		}
	})

	t.Run("Response False returns nil", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Missing Film", 2024)
		if err != nil || meta != nil {
			t.Fatalf("expected (nil, nil), got (%+v, %v)", meta, err)
		}
	})

	t.Run("empty API key returns nil without request", func(t *testing.T) {
		before := hits
		noKey := &OMDBClient{APIKey: "", BaseURL: srv.URL, HTTPClient: srv.Client()}
		meta, err := noKey.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err != nil || meta != nil {
			t.Fatalf("expected (nil, nil), got (%+v, %v)", meta, err)
		}
		if hits != before {
			t.Errorf("expected no HTTP request when APIKey is empty, hits increased from %d to %d", before, hits)
		}
	})

	t.Run("non-2xx status returns error", func(t *testing.T) {
		meta, err := client.Lookup(context.Background(), "Movie", "Server Error", 2024)
		if err == nil || meta != nil {
			t.Fatalf("expected error on 502 status, got (%+v, %v)", meta, err)
		}
	})

	t.Run("transport error never leaks API key", func(t *testing.T) {
		secretKey := "SUPER_SECRET_OMDB_KEY_123456"
		broken := &OMDBClient{
			APIKey:  secretKey,
			BaseURL: "http://127.0.0.1:1",
		}
		_, err := broken.Lookup(context.Background(), "Movie", "Inception", 2010)
		if err == nil {
			t.Fatal("expected transport error")
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Fatalf("OMDb transport error leaked API key: %v", err)
		}
	})
}
