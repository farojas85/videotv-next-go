package scanner

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type memoryCatalogStore struct {
	records []CatalogRecord
	failIDs map[string]error
}

func (m *memoryCatalogStore) UpsertMedia(_ context.Context, item CatalogRecord) error {
	if m.failIDs != nil {
		if err, ok := m.failIDs[item.ItemID]; ok {
			return err
		}
	}
	m.records = append(m.records, item)
	return nil
}

func TestJellyfinSyncer_Sync(t *testing.T) {
	var capturedAuth string
	var capturedPath string
	var capturedQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedPath = r.URL.Path
		capturedQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Items": [
				{
					"Id": "0123456789abcdef0123456789abcdef9999",
					"Name": "Inception",
					"Overview": "A thief steals corporate secrets.",
					"ProductionYear": 2010,
					"OfficialRating": "PG-13",
					"Genres": ["Sci-Fi", "Action"],
					"Type": "Movie",
					"Path": "/media/movies/Inception (2010)/Inception.mp4",
					"ImageTags": {"Primary": "tag-primary"},
					"BackdropImageTags": ["tag-bg-0"],
					"ProviderIds": {"Tmdb": "27205", "Imdb": "tt1375666"}
				},
				{
					"Id": "series-id-123",
					"Name": "Breaking Bad",
					"Overview": "Chemistry teacher turns to crime.",
					"ProductionYear": 2008,
					"OfficialRating": "TV-MA",
					"Genres": ["Drama", "Crime"],
					"Type": "Series",
					"Path": "/media/shows/Breaking Bad",
					"ImageTags": {},
					"BackdropImageTags": [],
					"ProviderIds": {"Tmdb": "1396"}
				}
			]
		}`))
	}))
	defer srv.Close()

	store := &memoryCatalogStore{}
	syncer := NewJellyfinSyncer(srv.URL, "secret-jf-key", store)
	syncer.HTTPClient = srv.Client()

	summary, err := syncer.Sync(context.Background())
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if wantAuth := `MediaBrowser Token="secret-jf-key"`; capturedAuth != wantAuth {
		t.Errorf("Authorization header = %q, want %q", capturedAuth, wantAuth)
	}
	if capturedPath != "/Items" {
		t.Errorf("request path = %q, want /Items", capturedPath)
	}
	for _, wantParam := range []string{"Recursive=true", "IncludeItemTypes=Movie%2CSeries", "Overview"} {
		if !strings.Contains(capturedQuery, wantParam) {
			t.Errorf("query %q missing expected fragment %q", capturedQuery, wantParam)
		}
	}

	if summary.Total != 2 || summary.Synced != 2 || summary.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(store.records) != 2 {
		t.Fatalf("stored %d records, want 2", len(store.records))
	}

	movie := store.records[0]
	if movie.ItemID != "0123456789abcdef0123456789abcdef" {
		t.Errorf("movie.ItemID = %q, want 32-char truncated ID", movie.ItemID)
	}
	if movie.Title != "Inception" || movie.Type != "Movie" || movie.Year != 2010 || movie.Rating != "PG-13" {
		t.Errorf("unexpected movie core fields: %+v", movie)
	}
	if !reflect.DeepEqual(movie.Genres, []string{"Sci-Fi", "Action"}) {
		t.Errorf("movie.Genres = %v", movie.Genres)
	}
	wantPrimary := srv.URL + "/Items/0123456789abcdef0123456789abcdef9999/Images/Primary"
	wantBackdrop := srv.URL + "/Items/0123456789abcdef0123456789abcdef9999/Images/Backdrop/0"
	if movie.Metadata["PrimaryImageUrl"] != wantPrimary {
		t.Errorf("PrimaryImageUrl = %v, want %q", movie.Metadata["PrimaryImageUrl"], wantPrimary)
	}
	if movie.Metadata["BackdropImageUrl"] != wantBackdrop {
		t.Errorf("BackdropImageUrl = %v, want %q", movie.Metadata["BackdropImageUrl"], wantBackdrop)
	}
	if movie.Metadata["Path"] != "/media/movies/Inception (2010)/Inception.mp4" {
		t.Errorf("Path = %v", movie.Metadata["Path"])
	}
	if movie.Metadata["TmdbId"] != "27205" || movie.Metadata["ImdbId"] != "tt1375666" {
		t.Errorf("provider IDs = TmdbId:%v ImdbId:%v", movie.Metadata["TmdbId"], movie.Metadata["ImdbId"])
	}
	if !reflect.DeepEqual(movie.Metadata["MetadataSources"], []string{"jellyfin"}) {
		t.Errorf("MetadataSources = %v", movie.Metadata["MetadataSources"])
	}

	series := store.records[1]
	if series.ItemID != "series-id-123" || series.Type != "Series" || series.Title != "Breaking Bad" {
		t.Errorf("unexpected series core fields: %+v", series)
	}
	if _, exists := series.Metadata["PrimaryImageUrl"]; exists {
		t.Errorf("expected no PrimaryImageUrl when ImageTags.Primary is empty, got %v", series.Metadata["PrimaryImageUrl"])
	}
	if _, exists := series.Metadata["BackdropImageUrl"]; exists {
		t.Errorf("expected no BackdropImageUrl when BackdropImageTags is empty, got %v", series.Metadata["BackdropImageUrl"])
	}
	if series.Metadata["TmdbId"] != "1396" {
		t.Errorf("series TmdbId = %v, want 1396", series.Metadata["TmdbId"])
	}
	if _, exists := series.Metadata["ImdbId"]; exists {
		t.Errorf("expected no ImdbId for series, got %v", series.Metadata["ImdbId"])
	}
}

func TestJellyfinSyncer_Errors(t *testing.T) {
	t.Run("unconfigured missing server url or api key", func(t *testing.T) {
		cases := []struct {
			name      string
			serverURL string
			apiKey    string
		}{
			{name: "missing url", serverURL: "", apiKey: "key"},
			{name: "missing api key", serverURL: "http://localhost:8096", apiKey: ""},
			{name: "both empty", serverURL: "   ", apiKey: "   "},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				syncer := NewJellyfinSyncer(tc.serverURL, tc.apiKey, &memoryCatalogStore{})
				_, err := syncer.Sync(context.Background())
				if !errors.Is(err, ErrJellyfinNotConfigured) {
					t.Fatalf("error = %v, want ErrJellyfinNotConfigured", err)
				}
			})
		}
	})

	t.Run("http error from jellyfin", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		syncer := NewJellyfinSyncer(srv.URL, "bad-key", &memoryCatalogStore{})
		syncer.HTTPClient = srv.Client()

		_, err := syncer.Sync(context.Background())
		if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
			t.Fatalf("error = %v, want HTTP 401 error", err)
		}
	})

	t.Run("partial store failure tracked in summary", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"Items": [
					{"Id": "ok-1", "Name": "Good Movie", "Type": "Movie"},
					{"Id": "bad-2", "Name": "Broken Movie", "Type": "Movie"}
				]
			}`))
		}))
		defer srv.Close()

		store := &memoryCatalogStore{
			failIDs: map[string]error{"bad-2": errors.New("db write failed")},
		}
		syncer := NewJellyfinSyncer(srv.URL, "key", store)
		syncer.HTTPClient = srv.Client()

		summary, err := syncer.Sync(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if summary.Total != 2 || summary.Synced != 1 || summary.Failed != 1 {
			t.Fatalf("unexpected summary: %+v", summary)
		}
		if len(summary.Errors) != 1 || !strings.Contains(summary.Errors[0], "db write failed") {
			t.Errorf("unexpected summary errors: %v", summary.Errors)
		}
	})
}
