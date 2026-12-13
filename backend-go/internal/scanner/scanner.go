package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"videotv-backend/internal/r2"
)

var ErrStorageNotConfigured = errors.New("r2 storage is not configured")

type Storage interface {
	IsConfigured() bool
	ListObjects(ctx context.Context, prefix string) ([]r2.ObjectInfo, error)
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	PutObject(ctx context.Context, key, contentType string, body io.Reader) error
}

type MetadataProvider interface {
	Lookup(ctx context.Context, mediaType, title string, year int) (*TMDBMetadata, error)
}

type CatalogRecord struct {
	ItemID   string
	Title    string
	Overview string
	Year     int
	Rating   string
	Genres   []string
	Type     string
	IsAdult  bool
	Metadata map[string]any
}

type CatalogStore interface {
	UpsertMedia(ctx context.Context, item CatalogRecord) error
}

type PGCatalogStore struct {
	pool *pgxpool.Pool
}

func NewPGCatalogStore(pool *pgxpool.Pool) *PGCatalogStore {
	return &PGCatalogStore{pool: pool}
}

func (s *PGCatalogStore) UpsertMedia(ctx context.Context, item CatalogRecord) error {
	if s == nil || s.pool == nil {
		return errors.New("database pool is nil")
	}

	genres := item.Genres
	if genres == nil {
		genres = []string{}
	}
	genresJSON, err := json.Marshal(genres)
	if err != nil {
		return fmt.Errorf("marshal genres: %w", err)
	}

	meta := item.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshal metadata: %w", err)
	}

	var overview *string
	if strings.TrimSpace(item.Overview) != "" {
		v := strings.TrimSpace(item.Overview)
		overview = &v
	}
	var year *int
	if item.Year > 0 {
		y := item.Year
		year = &y
	}
	var rating *string
	if strings.TrimSpace(item.Rating) != "" {
		r := strings.TrimSpace(item.Rating)
		rating = &r
	}

	_, err = s.pool.Exec(ctx,
		`INSERT INTO media_catalog (jellyfin_item_id, title, overview, year, rating, genres, type, is_adult, metadata, synced_at, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9::jsonb, NOW(), NOW(), NOW())
		 ON CONFLICT (jellyfin_item_id) DO UPDATE SET
		   title = CASE WHEN COALESCE((media_catalog.metadata->>'SeriesFolderLocked')::boolean, false) THEN media_catalog.title ELSE EXCLUDED.title END,
		   overview = COALESCE(EXCLUDED.overview, media_catalog.overview),
		   year = COALESCE(EXCLUDED.year, media_catalog.year),
		   rating = COALESCE(EXCLUDED.rating, media_catalog.rating),
		   genres = CASE WHEN jsonb_array_length(EXCLUDED.genres) > 0 THEN EXCLUDED.genres ELSE media_catalog.genres END,
		   type = EXCLUDED.type,
		   is_adult = EXCLUDED.is_adult,
		   metadata = CASE WHEN COALESCE((media_catalog.metadata->>'SeriesFolderLocked')::boolean, false)
		     THEN COALESCE(media_catalog.metadata, '{}'::jsonb) || (EXCLUDED.metadata - 'SeriesFolder')
		     ELSE COALESCE(media_catalog.metadata, '{}'::jsonb) || EXCLUDED.metadata END,
		   synced_at = NOW(),
		   updated_at = NOW()`,
		item.ItemID, item.Title, overview, year, rating, string(genresJSON), item.Type, item.IsAdult, string(metaJSON),
	)
	return err
}

type IndexHints struct {
	Type            string   `json:"type,omitempty"`
	IsAdult         *bool    `json:"is_adult,omitempty"`
	Title           string   `json:"title,omitempty"`
	Year            int      `json:"year,omitempty"`
	Rating          string   `json:"rating,omitempty"`
	DurationSeconds int      `json:"duration_seconds,omitempty"`
	PosterURL       string   `json:"poster_url,omitempty"`
	PosterKey       string   `json:"poster_key,omitempty"`
	Overview        string   `json:"overview,omitempty"`
	Genres          []string `json:"genres,omitempty"`
	Season          int      `json:"season,omitempty"`
	Episode         int      `json:"episode,omitempty"`
	EpisodeTitle    string   `json:"episode_title,omitempty"`
	Subtitles       []string `json:"subtitles,omitempty"`
	FileSize        int64    `json:"file_size,omitempty"`
}

type ScanItemResult struct {
	ItemID           string   `json:"item_id"`
	Key              string   `json:"key"`
	Title            string   `json:"title"`
	Type             string   `json:"type"`
	IsAdult          bool     `json:"is_adult"`
	Year             int      `json:"year,omitempty"`
	TMDBMatched      bool     `json:"tmdb_matched"`
	ProbeOK          bool     `json:"probe_ok"`
	PreviewGenerated bool     `json:"preview_generated"`
	MetadataSources  []string `json:"metadata_sources,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	Error            string   `json:"error,omitempty"`
}

type ScanSummary struct {
	Scanned int              `json:"scanned"`
	Indexed int              `json:"indexed"`
	Failed  int              `json:"failed"`
	Items   []ScanItemResult `json:"items"`
}

type Service struct {
	storage     Storage
	store       CatalogStore
	tmdb        MetadataProvider
	analyzer    MediaAnalyzer
	r2PublicURL string
}

func NewService(storage Storage, store CatalogStore, tmdb MetadataProvider, analyzer MediaAnalyzer, r2PublicURL string) *Service {
	return &Service{
		storage:     storage,
		store:       store,
		tmdb:        tmdb,
		analyzer:    analyzer,
		r2PublicURL: strings.TrimRight(strings.TrimSpace(r2PublicURL), "/"),
	}
}

func (s *Service) IsStorageConfigured() bool {
	return s != nil && s.storage != nil && s.storage.IsConfigured()
}

func (s *Service) LookupMetadata(ctx context.Context, mediaType, title string, year int) (*TMDBMetadata, error) {
	if s == nil || s.tmdb == nil {
		return nil, nil
	}
	normType := normalizeMediaType(mediaType)
	if normType == "" {
		normType = "Movie"
	}
	return s.tmdb.Lookup(ctx, normType, strings.TrimSpace(title), year)
}

func (s *Service) LookupSeriesMetadata(ctx context.Context, title string, year int) (*TMDBMetadata, error) {
	return s.LookupMetadata(ctx, "Series", title, year)
}

func (s *Service) IndexKey(ctx context.Context, key string, hints *IndexHints) (*ScanItemResult, error) {
	cleanedKey := strings.TrimPrefix(strings.TrimSpace(key), "/")
	if cleanedKey == "" {
		return nil, errors.New("media key is required")
	}

	parsed := ParseKey(cleanedKey)
	mediaType := parsed.MediaType
	isAdult := parsed.IsAdult
	title := parsed.Title
	year := parsed.Year
	season := parsed.Season
	episode := parsed.Episode
	episodeTitle := parsed.EpisodeTitle
	var subtitles []string
	var fileSize int64

	if hints != nil {
		if strings.EqualFold(strings.TrimSpace(hints.Type), "adult") {
			isAdult = true
			mediaType = "Movie"
		} else if norm := normalizeMediaType(hints.Type); norm != "" {
			mediaType = norm
		}
		if hints.IsAdult != nil {
			isAdult = *hints.IsAdult
		}
		if strings.TrimSpace(hints.Title) != "" {
			title = strings.TrimSpace(hints.Title)
		}
		if hints.Year > 0 {
			year = hints.Year
		}
		if hints.Season > 0 {
			season = hints.Season
		}
		if hints.Episode > 0 {
			episode = hints.Episode
		}
		if strings.TrimSpace(hints.EpisodeTitle) != "" {
			episodeTitle = strings.TrimSpace(hints.EpisodeTitle)
		}
		if len(hints.Subtitles) > 0 {
			subtitles = append([]string(nil), hints.Subtitles...)
		}
		if hints.FileSize > 0 {
			fileSize = hints.FileSize
		}
	}

	if title == "" {
		title = path.Base(cleanedKey)
	}

	res := &ScanItemResult{
		ItemID:  parsed.ItemID,
		Key:     cleanedKey,
		Title:   title,
		Type:    mediaType,
		IsAdult: isAdult,
		Year:    year,
	}

	// 1. External metadata cascade enrichment (TMDB -> OMDb, non-fatal)
	var tmdbMeta *TMDBMetadata
	var metadataSources []string
	if s.tmdb != nil {
		meta, err := s.tmdb.Lookup(ctx, mediaType, title, year)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("metadata lookup failed: %v", err))
		} else if meta != nil {
			tmdbMeta = meta
			if len(meta.Warnings) > 0 {
				res.Warnings = append(res.Warnings, meta.Warnings...)
			}
			if len(meta.Sources) > 0 {
				for _, src := range meta.Sources {
					metadataSources = appendUnique(metadataSources, src)
				}
			} else if strings.TrimSpace(meta.Source) != "" {
				metadataSources = appendUnique(metadataSources, meta.Source)
			} else {
				metadataSources = appendUnique(metadataSources, "tmdb")
			}

			for _, src := range metadataSources {
				if src == "tmdb" {
					res.TMDBMatched = true
					break
				}
			}
			if meta.TMDBID > 0 {
				res.TMDBMatched = true
			}

			if meta.Title != "" {
				title = meta.Title
				res.Title = title
			}
			if meta.Year > 0 {
				year = meta.Year
				res.Year = year
			}
		}
	}

	// 2. Media analysis + preview generation (non-fatal)
	var probeInfo *ProbeInfo
	var previewKey string
	if s.storage != nil && s.storage.IsConfigured() && s.analyzer != nil {
		presignedURL, err := s.storage.PresignGet(ctx, cleanedKey, 15*time.Minute)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("presign get failed: %v", err))
		} else {
			pi, err := s.analyzer.Probe(ctx, presignedURL)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("ffprobe failed: %v", err))
			} else if pi != nil {
				probeInfo = pi
				res.ProbeOK = true
			}

			seekSec := 15.0
			if probeInfo != nil && probeInfo.DurationSeconds > 0 {
				seekSec = math.Min(probeInfo.DurationSeconds*0.15, 60.0)
			}

			thumbBytes, err := s.analyzer.GenerateThumbnail(ctx, presignedURL, seekSec)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("thumbnail generation failed: %v", err))
			} else if len(thumbBytes) > 0 {
				candidateKey := fmt.Sprintf("previews/%s.jpg", parsed.ItemID)
				if err := s.storage.PutObject(ctx, candidateKey, "image/jpeg", bytes.NewReader(thumbBytes)); err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("preview upload failed: %v", err))
				} else {
					previewKey = candidateKey
					res.PreviewGenerated = true
				}
			}
		}
	}

	// 3. Assemble JSONB metadata
	metadata := map[string]any{
		"Path": cleanedKey,
	}

	var previewPublicURL string
	if previewKey != "" {
		metadata["PreviewKey"] = previewKey
		if s.r2PublicURL != "" {
			previewPublicURL = s.r2PublicURL + "/" + previewKey
		}
	}

	var overview, rating string
	var genres []string

	if tmdbMeta != nil {
		overview = tmdbMeta.Overview
		rating = tmdbMeta.Rating
		genres = append([]string(nil), tmdbMeta.Genres...)
		if tmdbMeta.TMDBID > 0 {
			metadata["TmdbId"] = tmdbMeta.TMDBID
		}
		if tmdbMeta.IMDbID != "" {
			metadata["ImdbId"] = tmdbMeta.IMDbID
		}
		if tmdbMeta.VoteAverage > 0 {
			metadata["VoteAverage"] = tmdbMeta.VoteAverage
		}
		if tmdbMeta.RuntimeMinutes > 0 {
			durSec := tmdbMeta.RuntimeMinutes * 60
			metadata["DurationSeconds"] = durSec
			metadata["DurationTicks"] = int64(durSec) * 10000000
		}
		if tmdbMeta.PrimaryImageURL != "" {
			metadata["PrimaryImageUrl"] = tmdbMeta.PrimaryImageURL
		}
		if tmdbMeta.BackdropImageURL != "" {
			metadata["BackdropImageUrl"] = tmdbMeta.BackdropImageURL
		}
	}

	// Fill any still-empty fields from embedded ffprobe container tags.
	if probeInfo != nil {
		usedTags := false
		if strings.TrimSpace(overview) == "" && probeInfo.Tags.Overview != "" {
			overview = probeInfo.Tags.Overview
			usedTags = true
		}
		if len(genres) == 0 && len(probeInfo.Tags.Genres) > 0 {
			genres = append([]string(nil), probeInfo.Tags.Genres...)
			usedTags = true
		}
		if year == 0 && probeInfo.Tags.Year > 0 {
			year = probeInfo.Tags.Year
			res.Year = year
			usedTags = true
		}
		if usedTags {
			metadataSources = appendUnique(metadataSources, "ffprobe_tags")
		}
	}

	// Explicit manual hints from admin override overview/genres/rating/poster/duration.
	if hints != nil {
		usedManual := false
		if ov := strings.TrimSpace(hints.Overview); ov != "" {
			overview = ov
			usedManual = true
		}
		if cleanedGenres := cleanStringList(hints.Genres); len(cleanedGenres) > 0 {
			genres = cleanedGenres
			usedManual = true
		}
		if rt := strings.TrimSpace(hints.Rating); rt != "" {
			rating = rt
			usedManual = true
		}
		if hints.DurationSeconds > 0 {
			metadata["DurationSeconds"] = hints.DurationSeconds
			metadata["DurationTicks"] = int64(hints.DurationSeconds) * 10000000
			usedManual = true
		}
		if pk := strings.TrimPrefix(strings.TrimSpace(hints.PosterKey), "/"); pk != "" {
			metadata["PosterKey"] = pk
			if s.r2PublicURL != "" {
				pub := s.r2PublicURL + "/" + pk
				metadata["PrimaryImageUrl"] = pub
				metadata["BackdropImageUrl"] = pub
			}
			usedManual = true
		}
		if pu := strings.TrimSpace(hints.PosterURL); pu != "" {
			metadata["PrimaryImageUrl"] = pu
			if _, hasBg := metadata["BackdropImageUrl"]; !hasBg {
				metadata["BackdropImageUrl"] = pu
			}
			usedManual = true
		}
		if usedManual {
			metadataSources = appendUnique(metadataSources, "manual")
		}
	}

	usedPreview := false
	if _, hasPrimary := metadata["PrimaryImageUrl"]; !hasPrimary && previewPublicURL != "" {
		metadata["PrimaryImageUrl"] = previewPublicURL
		usedPreview = true
	}
	if _, hasBackdrop := metadata["BackdropImageUrl"]; !hasBackdrop && previewPublicURL != "" {
		metadata["BackdropImageUrl"] = previewPublicURL
		usedPreview = true
	}
	if usedPreview {
		metadataSources = appendUnique(metadataSources, "ffmpeg_preview")
	}

	if len(metadataSources) > 0 {
		metadata["MetadataSources"] = metadataSources
		res.MetadataSources = metadataSources
	}

	if probeInfo != nil {
		if probeInfo.DurationSeconds > 0 {
			metadata["DurationSeconds"] = probeInfo.DurationSeconds
			metadata["DurationTicks"] = probeInfo.DurationTicks
		}
		if probeInfo.Resolution != "" {
			metadata["Resolution"] = probeInfo.Resolution
		}
		if probeInfo.Width > 0 {
			metadata["Width"] = probeInfo.Width
		}
		if probeInfo.Height > 0 {
			metadata["Height"] = probeInfo.Height
		}
		if probeInfo.VideoCodec != "" {
			metadata["VideoCodec"] = probeInfo.VideoCodec
		}
		if len(probeInfo.AudioTracks) > 0 {
			metadata["AudioTracks"] = probeInfo.AudioTracks
		}
		if len(probeInfo.SubtitleTracks) > 0 {
			metadata["SubtitleTracks"] = probeInfo.SubtitleTracks
		}
	}

	if len(subtitles) > 0 {
		metadata["ExternalSubtitles"] = subtitles
	}
	if fileSize > 0 {
		metadata["FileSize"] = fileSize
	}
	if parsed.SeriesFolder != "" {
		metadata["SeriesFolder"] = parsed.SeriesFolder
	}
	if season > 0 {
		metadata["Season"] = season
	}
	if episode > 0 {
		metadata["Episode"] = episode
	}
	if episodeTitle != "" {
		metadata["EpisodeTitle"] = episodeTitle
	}

	// 4. Upsert into media_catalog
	record := CatalogRecord{
		ItemID:   parsed.ItemID,
		Title:    title,
		Overview: overview,
		Year:     year,
		Rating:   rating,
		Genres:   genres,
		Type:     mediaType,
		IsAdult:  isAdult,
		Metadata: metadata,
	}

	if s.store != nil {
		if err := s.store.UpsertMedia(ctx, record); err != nil {
			res.Error = err.Error()
			return res, err
		}
	}

	return res, nil
}

func (s *Service) ScanBucket(ctx context.Context, prefix string) (*ScanSummary, error) {
	if s == nil || s.storage == nil || !s.storage.IsConfigured() {
		return nil, ErrStorageNotConfigured
	}

	objects, err := s.storage.ListObjects(ctx, prefix)
	if err != nil {
		return nil, err
	}

	subtitlesByDir := make(map[string][]string)
	var videos []r2.ObjectInfo

	for _, obj := range objects {
		k := strings.TrimPrefix(strings.TrimSpace(obj.Key), "/")
		if k == "" || strings.HasSuffix(k, "/") || strings.HasPrefix(k, "previews/") || strings.HasPrefix(k, "optimized/") {
			continue
		}
		pm := ParseKey(k)
		if pm.IsSubtitle {
			dir := path.Dir(k)
			subtitlesByDir[dir] = append(subtitlesByDir[dir], k)
			continue
		}
		if pm.IsVideo {
			videos = append(videos, obj)
		}
	}

	summary := &ScanSummary{
		Scanned: len(videos),
		Items:   make([]ScanItemResult, 0, len(videos)),
	}

	var mu sync.Mutex
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(4)

	for _, vid := range videos {
		vid := vid
		g.Go(func() error {
			k := strings.TrimPrefix(strings.TrimSpace(vid.Key), "/")
			dir := path.Dir(k)
			hints := &IndexHints{
				Subtitles: subtitlesByDir[dir],
				FileSize:  vid.Size,
			}

			res, idxErr := s.IndexKey(gCtx, k, hints)
			mu.Lock()
			defer mu.Unlock()
			if idxErr != nil {
				summary.Failed++
				if res == nil {
					res = &ScanItemResult{
						ItemID: DeterministicID(k),
						Key:    k,
						Error:  idxErr.Error(),
					}
				}
				summary.Items = append(summary.Items, *res)
				return nil
			}
			summary.Indexed++
			summary.Items = append(summary.Items, *res)
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, err
	}

	sort.Slice(summary.Items, func(i, j int) bool {
		return summary.Items[i].Key < summary.Items[j].Key
	})

	return summary, nil
}

func normalizeMediaType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "movie", "movies":
		return "Movie"
	case "show", "shows", "series", "tv":
		return "Series"
	default:
		return ""
	}
}
