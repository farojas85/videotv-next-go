package scanner

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"videotv-backend/internal/r2"
)

func TestParseFFprobeJSON(t *testing.T) {
	sample := []byte(`{
		"format": {
			"duration": "7200.500",
			"bit_rate": "5200000"
		},
		"streams": [
			{
				"index": 0,
				"codec_type": "video",
				"codec_name": "h264",
				"width": 1920,
				"height": 1080
			},
			{
				"index": 1,
				"codec_type": "audio",
				"codec_name": "aac",
				"channels": 6,
				"tags": {"language": "spa", "title": "Español 5.1"}
			},
			{
				"index": 2,
				"codec_type": "subtitle",
				"codec_name": "subrip",
				"tags": {"language": "eng", "title": "English"}
			}
		]
	}`)

	info, err := ParseFFprobeJSON(sample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.DurationSeconds != 7200.5 {
		t.Errorf("DurationSeconds = %v, want 7200.5", info.DurationSeconds)
	}
	if info.DurationTicks != 72005000000 {
		t.Errorf("DurationTicks = %d, want 72005000000", info.DurationTicks)
	}
	if info.Width != 1920 || info.Height != 1080 || info.Resolution != "1080p" {
		t.Errorf("unexpected video dimensions: %dx%d (%s)", info.Width, info.Height, info.Resolution)
	}
	if info.VideoCodec != "h264" || info.Bitrate != 5200000 {
		t.Errorf("unexpected codec/bitrate: %s / %d", info.VideoCodec, info.Bitrate)
	}
	if len(info.AudioTracks) != 1 || info.AudioTracks[0].Language != "spa" || info.AudioTracks[0].Channels != 6 {
		t.Errorf("unexpected audio tracks: %+v", info.AudioTracks)
	}
	if len(info.SubtitleTracks) != 1 || info.SubtitleTracks[0].Language != "eng" {
		t.Errorf("unexpected subtitle tracks: %+v", info.SubtitleTracks)
	}

	if _, err := ParseFFprobeJSON([]byte(`{invalid`)); err == nil {
		t.Fatal("expected error for malformed ffprobe JSON")
	}
}

type mockStorage struct {
	configured bool
	objects    []r2.ObjectInfo
	listErr    error
	putErr     error

	mu      sync.Mutex
	uploads map[string][]byte
}

func (m *mockStorage) IsConfigured() bool { return m.configured }

func (m *mockStorage) ListObjects(_ context.Context, _ string) ([]r2.ObjectInfo, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.objects, nil
}

func (m *mockStorage) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://r2.example.test/" + key, nil
}

func (m *mockStorage) PutObject(_ context.Context, key, _ string, body io.Reader) error {
	if m.putErr != nil {
		return m.putErr
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uploads == nil {
		m.uploads = make(map[string][]byte)
	}
	m.uploads[key] = data
	return nil
}

type mockTMDB struct {
	fn func(mediaType, title string, year int) (*TMDBMetadata, error)
}

func (m *mockTMDB) Lookup(_ context.Context, mediaType, title string, year int) (*TMDBMetadata, error) {
	if m.fn != nil {
		return m.fn(mediaType, title, year)
	}
	return nil, nil
}

type mockAnalyzer struct {
	probeInfo *ProbeInfo
	probeErr  error
	thumb     []byte
	thumbErr  error

	mu           sync.Mutex
	lastSeekSecs float64
}

func (m *mockAnalyzer) Probe(_ context.Context, _ string) (*ProbeInfo, error) {
	return m.probeInfo, m.probeErr
}

func (m *mockAnalyzer) GenerateThumbnail(_ context.Context, _ string, seekSeconds float64) ([]byte, error) {
	m.mu.Lock()
	m.lastSeekSecs = seekSeconds
	m.mu.Unlock()
	return m.thumb, m.thumbErr
}

type mockCatalogStore struct {
	mu      sync.Mutex
	records map[string]CatalogRecord
	err     error
}

func (m *mockCatalogStore) UpsertMedia(_ context.Context, item CatalogRecord) error {
	if m.err != nil {
		return m.err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.records == nil {
		m.records = make(map[string]CatalogRecord)
	}
	m.records[item.ItemID] = item
	return nil
}

func TestService_IndexKey_FullPipeline(t *testing.T) {
	storage := &mockStorage{configured: true}
	store := &mockCatalogStore{}
	tmdb := &mockTMDB{
		fn: func(mediaType, title string, year int) (*TMDBMetadata, error) {
			return &TMDBMetadata{
				TMDBID:           27205,
				Title:            "El Origen",
				Overview:         "Sueños dentro de sueños.",
				Year:             2010,
				Rating:           "PG-13",
				VoteAverage:      8.4,
				Genres:           []string{"Acción", "Ciencia Ficción"},
				PrimaryImageURL:  "https://image.tmdb.org/t/p/w500/p.jpg",
				BackdropImageURL: "https://image.tmdb.org/t/p/w1280/b.jpg",
			}, nil
		},
	}
	analyzer := &mockAnalyzer{
		probeInfo: &ProbeInfo{
			DurationSeconds: 600,
			DurationTicks:   6000000000,
			Width:           1920,
			Height:          1080,
			Resolution:      "1080p",
			VideoCodec:      "h264",
		},
		thumb: []byte{0xFF, 0xD8, 0xFF, 0xD9},
	}

	svc := NewService(storage, store, tmdb, analyzer, "https://cdn.example.test")
	res, err := svc.IndexKey(context.Background(), "movies/Inception (2010)/Inception (2010).mp4", &IndexHints{
		FileSize: 1024 * 1024,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.TMDBMatched || !res.ProbeOK || !res.PreviewGenerated {
		t.Fatalf("expected full enrichment flags, got %+v", res)
	}
	if analyzer.lastSeekSecs != 60.0 {
		t.Errorf("seekSeconds = %v, want capped 60.0", analyzer.lastSeekSecs)
	}

	previewKey := "previews/" + res.ItemID + ".jpg"
	if len(storage.uploads[previewKey]) == 0 {
		t.Fatalf("expected preview uploaded at %s", previewKey)
	}

	rec, ok := store.records[res.ItemID]
	if !ok {
		t.Fatalf("expected catalog record for %s", res.ItemID)
	}
	if rec.Title != "El Origen" || rec.Type != "Movie" || rec.Year != 2010 {
		t.Errorf("unexpected catalog record: %+v", rec)
	}
	if rec.Metadata["PrimaryImageUrl"] != "https://image.tmdb.org/t/p/w500/p.jpg" {
		t.Errorf("unexpected PrimaryImageUrl: %v", rec.Metadata["PrimaryImageUrl"])
	}
	if rec.Metadata["PreviewKey"] != previewKey {
		t.Errorf("unexpected PreviewKey: %v", rec.Metadata["PreviewKey"])
	}
}

func TestService_IndexKey_FallbackPreviewAndNonFatalWarnings(t *testing.T) {
	storage := &mockStorage{configured: true}
	store := &mockCatalogStore{}
	tmdb := &mockTMDB{
		fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
			return nil, errors.New("tmdb timeout")
		},
	}
	analyzer := &mockAnalyzer{
		probeErr: errors.New("ffprobe missing"),
		thumb:    []byte{0xFF, 0xD8, 0xFF},
	}

	svc := NewService(storage, store, tmdb, analyzer, "https://cdn.example.test/")
	res, err := svc.IndexKey(context.Background(), "movies/My Indie Film (2025)/film.mp4", nil)
	if err != nil {
		t.Fatalf("expected non-fatal indexing, got error: %v", err)
	}
	if res.TMDBMatched || res.ProbeOK || !res.PreviewGenerated {
		t.Fatalf("unexpected flags: %+v", res)
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("expected 2 warnings, got %v", res.Warnings)
	}
	if analyzer.lastSeekSecs != 15.0 {
		t.Errorf("expected default 15s seek when duration unknown, got %v", analyzer.lastSeekSecs)
	}

	rec := store.records[res.ItemID]
	wantPreviewURL := "https://cdn.example.test/previews/" + res.ItemID + ".jpg"
	if rec.Metadata["PrimaryImageUrl"] != wantPreviewURL {
		t.Errorf("PrimaryImageUrl = %v, want %s", rec.Metadata["PrimaryImageUrl"], wantPreviewURL)
	}
	if rec.Metadata["BackdropImageUrl"] != wantPreviewURL {
		t.Errorf("BackdropImageUrl = %v, want %s", rec.Metadata["BackdropImageUrl"], wantPreviewURL)
	}
}

func TestService_ScanBucket(t *testing.T) {
	storage := &mockStorage{
		configured: true,
		objects: []r2.ObjectInfo{
			{Key: "previews/already-generated.jpg", Size: 1200},
			{Key: "movies/Inception (2010)/Inception (2010).mp4", Size: 2048},
			{Key: "movies/Inception (2010)/Inception (2010).es.vtt", Size: 128},
			{Key: "shows/Dark (2017)/Season 01/Dark - S01E01.mkv", Size: 4096},
			{Key: "notes/readme.txt", Size: 64},
		},
	}
	store := &mockCatalogStore{}
	analyzer := &mockAnalyzer{
		probeInfo: &ProbeInfo{DurationSeconds: 100, DurationTicks: 1000000000, Resolution: "720p"},
		thumb:     []byte{0xFF, 0xD8},
	}

	svc := NewService(storage, store, &mockTMDB{}, analyzer, "")
	summary, err := svc.ScanBucket(context.Background(), "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.Scanned != 2 || summary.Indexed != 2 || summary.Failed != 0 {
		t.Fatalf("unexpected summary counts: %+v", summary)
	}
	if len(summary.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(summary.Items))
	}

	inceptionID := DeterministicID("movies/Inception (2010)/Inception (2010).mp4")
	rec, ok := store.records[inceptionID]
	if !ok {
		t.Fatal("expected Inception record in catalog store")
	}
	subs, ok := rec.Metadata["ExternalSubtitles"].([]string)
	if !ok || len(subs) != 1 || subs[0] != "movies/Inception (2010)/Inception (2010).es.vtt" {
		t.Errorf("expected grouped subtitle for Inception, got %#v", rec.Metadata["ExternalSubtitles"])
	}
}

func TestParseFFprobeJSON_EmbeddedTags(t *testing.T) {
	tests := []struct {
		name     string
		payload  string
		wantTags EmbeddedTags
	}{
		{
			name: "synopsis preferred over description and comment with mixed case keys",
			payload: `{
				"format": {
					"duration": "120",
					"tags": {
						"TITLE": "Embedded Title",
						"Synopsis": "Primary synopsis text.",
						"description": "Secondary description.",
						"comment": "Fallback comment.",
						"Genre": "Sci-Fi, Action / Adventure; Drama",
						"DATE": "2019-07-04"
					}
				},
				"streams": []
			}`,
			wantTags: EmbeddedTags{
				Title:    "Embedded Title",
				Overview: "Primary synopsis text.",
				Genres:   []string{"Sci-Fi", "Action", "Adventure", "Drama"},
				Year:     2019,
			},
		},
		{
			name: "falls back to comment and year tag",
			payload: `{
				"format": {
					"duration": "90",
					"tags": {
						"comment": "Comment synopsis.",
						"genre": "Documentary",
						"year": "1998"
					}
				},
				"streams": []
			}`,
			wantTags: EmbeddedTags{
				Overview: "Comment synopsis.",
				Genres:   []string{"Documentary"},
				Year:     1998,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := ParseFFprobeJSON([]byte(tt.payload))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(info.Tags, tt.wantTags) {
				t.Errorf("Tags = %+v, want %+v", info.Tags, tt.wantTags)
			}
		})
	}
}

func TestService_IndexKey_CascadeTMDBPartialCompletedByOMDB(t *testing.T) {
	storage := &mockStorage{configured: true}
	store := &mockCatalogStore{}
	cascade := NewCascadeProvider(
		NamedProvider{
			Name: "tmdb",
			Provider: &mockTMDB{
				fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
					return &TMDBMetadata{
						TMDBID:           4242,
						Title:            "Película Mixta",
						Year:             2023,
						PrimaryImageURL:  "https://image.tmdb.org/t/p/w500/mix.jpg",
						BackdropImageURL: "https://image.tmdb.org/t/p/w1280/mix-bg.jpg",
					}, nil
				},
			},
		},
		NamedProvider{
			Name: "omdb",
			Provider: &mockTMDB{
				fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
					return &TMDBMetadata{
						Overview: "Sinopsis completada desde OMDb.",
						Genres:   []string{"Mystery", "Drama"},
						Rating:   "PG-13",
						IMDbID:   "tt9999999",
					}, nil
				},
			},
		},
	)

	svc := NewService(storage, store, cascade, &mockAnalyzer{}, "https://cdn.example.test")
	res, err := svc.IndexKey(context.Background(), "movies/Pelicula Mixta (2023)/movie.mp4", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.TMDBMatched {
		t.Error("expected TMDBMatched = true")
	}
	if !reflect.DeepEqual(res.MetadataSources, []string{"tmdb", "omdb"}) {
		t.Errorf("MetadataSources = %v, want [tmdb omdb]", res.MetadataSources)
	}

	rec := store.records[res.ItemID]
	if rec.Overview != "Sinopsis completada desde OMDb." || rec.Rating != "PG-13" {
		t.Errorf("unexpected merged record fields: %+v", rec)
	}
	if !reflect.DeepEqual(rec.Genres, []string{"Mystery", "Drama"}) {
		t.Errorf("Genres = %v, want [Mystery Drama]", rec.Genres)
	}
	if rec.Metadata["ImdbId"] != "tt9999999" {
		t.Errorf("ImdbId = %v, want tt9999999", rec.Metadata["ImdbId"])
	}
	if !reflect.DeepEqual(rec.Metadata["MetadataSources"], []string{"tmdb", "omdb"}) {
		t.Errorf("metadata[MetadataSources] = %v, want [tmdb omdb]", rec.Metadata["MetadataSources"])
	}
}

func TestService_IndexKey_FallbackToFFprobeTagsAndPreview(t *testing.T) {
	storage := &mockStorage{configured: true}
	store := &mockCatalogStore{}
	cascade := NewCascadeProvider(
		NamedProvider{Name: "tmdb", Provider: &mockTMDB{}},
		NamedProvider{Name: "omdb", Provider: &mockTMDB{}},
	)
	analyzer := &mockAnalyzer{
		probeInfo: &ProbeInfo{
			DurationSeconds: 180,
			DurationTicks:   1800000000,
			Resolution:      "1080p",
			Tags: EmbeddedTags{
				Overview: "Sinopsis desde contenedor MKV.",
				Genres:   []string{"Indie", "Drama"},
				Year:     2024,
			},
		},
		thumb: []byte{0xFF, 0xD8, 0xFF, 0xD9},
	}

	svc := NewService(storage, store, cascade, analyzer, "https://cdn.example.test")
	res, err := svc.IndexKey(context.Background(), "movies/Local Film/local.mkv", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.TMDBMatched {
		t.Error("expected TMDBMatched = false")
	}
	if !reflect.DeepEqual(res.MetadataSources, []string{"ffprobe_tags", "ffmpeg_preview"}) {
		t.Errorf("MetadataSources = %v, want [ffprobe_tags ffmpeg_preview]", res.MetadataSources)
	}
	if res.Year != 2024 {
		t.Errorf("Year = %d, want 2024 from ffprobe tags", res.Year)
	}

	rec := store.records[res.ItemID]
	if rec.Overview != "Sinopsis desde contenedor MKV." || rec.Year != 2024 {
		t.Errorf("unexpected record from ffprobe tags: %+v", rec)
	}
	if !reflect.DeepEqual(rec.Genres, []string{"Indie", "Drama"}) {
		t.Errorf("Genres = %v, want [Indie Drama]", rec.Genres)
	}
	wantPreview := "https://cdn.example.test/previews/" + res.ItemID + ".jpg"
	if rec.Metadata["PrimaryImageUrl"] != wantPreview || rec.Metadata["BackdropImageUrl"] != wantPreview {
		t.Errorf("expected preview fallback URLs %s, got primary=%v backdrop=%v", wantPreview, rec.Metadata["PrimaryImageUrl"], rec.Metadata["BackdropImageUrl"])
	}
}

func TestService_IndexKey_ManualHintsOverride(t *testing.T) {
	storage := &mockStorage{configured: false}
	store := &mockCatalogStore{}
	tmdb := &mockTMDB{
		fn: func(_, _ string, _ int) (*TMDBMetadata, error) {
			return &TMDBMetadata{
				TMDBID:   100,
				Source:   "tmdb",
				Title:    "Original Title",
				Overview: "TMDB overview.",
				Genres:   []string{"Action"},
			}, nil
		},
	}

	svc := NewService(storage, store, tmdb, nil, "")
	res, err := svc.IndexKey(context.Background(), "movies/Original Title (2025)/movie.mp4", &IndexHints{
		Overview: "Sinopsis editada manualmente.",
		Genres:   []string{"Documental", "Historia"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(res.MetadataSources, []string{"tmdb", "manual"}) {
		t.Errorf("MetadataSources = %v, want [tmdb manual]", res.MetadataSources)
	}

	rec := store.records[res.ItemID]
	if rec.Overview != "Sinopsis editada manualmente." {
		t.Errorf("Overview = %q, want manual override", rec.Overview)
	}
	if !reflect.DeepEqual(rec.Genres, []string{"Documental", "Historia"}) {
		t.Errorf("Genres = %v, want [Documental Historia]", rec.Genres)
	}
}

func TestService_ScanBucket_Unconfigured(t *testing.T) {
	svc := NewService(&mockStorage{configured: false}, &mockCatalogStore{}, nil, nil, "")
	_, err := svc.ScanBucket(context.Background(), "")
	if !errors.Is(err, ErrStorageNotConfigured) {
		t.Fatalf("expected ErrStorageNotConfigured, got %v", err)
	}
}
