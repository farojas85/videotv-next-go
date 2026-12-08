package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/r2"
	"videotv-backend/internal/scanner"
)

type EpisodeDTO struct {
	JellyfinItemID  string  `json:"jellyfin_item_id"`
	Title           string  `json:"title"`
	SeriesTitle     string  `json:"series_title"`
	Season          int     `json:"season"`
	Episode         int     `json:"episode"`
	Overview        *string `json:"overview,omitempty"`
	DurationSeconds int     `json:"duration_seconds,omitempty"`
	RuntimeTicks    int64   `json:"runtime_ticks,omitempty"`
	R2Key           string  `json:"r2_key"`
	ThumbnailURL    *string `json:"thumbnail_url,omitempty"`
}

type AdminSeriesSummary struct {
	ItemID            string      `json:"jellyfin_item_id"`
	Title             string      `json:"title"`
	Year              *int        `json:"year,omitempty"`
	FolderName        string      `json:"folder_name"`
	EpisodesCount     int         `json:"episodes_count"`
	SeasonsCount      int         `json:"seasons_count"`
	LatestSeason      int         `json:"latest_season"`
	NextEpisode       int         `json:"next_episode"`
	SeasonNextEpisode map[int]int `json:"season_next_episode,omitempty"`
	IsAdult           bool        `json:"is_adult"`
	PosterURL         *string     `json:"poster_url,omitempty"`
}

func metadataString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func metadataInt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	default:
		return 0
	}
}

func metadataInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	default:
		return 0
	}
}

func extractSeriesFolder(it MediaItem) string {
	if sf := metadataString(it.Metadata, "SeriesFolder"); sf != "" {
		return sf
	}
	rawPath := r2.KeyFromMediaPath(metadataString(it.Metadata, "Path"))
	if rawPath != "" {
		parts := strings.Split(rawPath, "/")
		if len(parts) >= 3 && (strings.EqualFold(parts[0], "shows") || strings.EqualFold(parts[0], "series") || strings.EqualFold(parts[0], "tv")) {
			return strings.TrimSpace(parts[1])
		}
	}
	return ""
}

func seriesGroupKey(it MediaItem) string {
	if it.Type != "Series" {
		return "item:" + it.JellyfinItemID
	}
	adultPrefix := "0"
	if it.IsAdult {
		adultPrefix = "1"
	}
	if folder := extractSeriesFolder(it); folder != "" {
		return adultPrefix + "|folder:" + strings.ToLower(folder)
	}
	return adultPrefix + "|title:" + strings.ToLower(strings.TrimSpace(it.Title))
}

type episodeExtracted struct {
	Season          int
	Episode         int
	EpisodeTitle    string
	DurationSeconds int
	RuntimeTicks    int64
	R2Key           string
}

func extractEpisodeInfo(it MediaItem) episodeExtracted {
	rawPath := metadataString(it.Metadata, "Path")
	r2Key := r2.KeyFromMediaPath(rawPath)

	season := metadataInt(it.Metadata, "Season")
	episode := metadataInt(it.Metadata, "Episode")
	epTitle := metadataString(it.Metadata, "EpisodeTitle")
	durSec := metadataInt(it.Metadata, "DurationSeconds")
	ticks := metadataInt64(it.Metadata, "DurationTicks")
	if ticks == 0 && durSec > 0 {
		ticks = int64(durSec) * 10000000
	}

	if r2Key != "" && (season == 0 || episode == 0 || epTitle == "") {
		parsed := scanner.ParseKey(r2Key)
		if season == 0 && parsed.Season > 0 {
			season = parsed.Season
		}
		if episode == 0 && parsed.Episode > 0 {
			episode = parsed.Episode
		}
		if epTitle == "" && parsed.EpisodeTitle != "" {
			epTitle = parsed.EpisodeTitle
		}
	}

	if season <= 0 {
		season = 1
	}

	return episodeExtracted{
		Season:          season,
		Episode:         episode,
		EpisodeTitle:    epTitle,
		DurationSeconds: durSec,
		RuntimeTicks:    ticks,
		R2Key:           r2Key,
	}
}

func buildSortedEpisodes(seriesItems []MediaItem) []EpisodeDTO {
	type enriched struct {
		item MediaItem
		info episodeExtracted
	}
	list := make([]enriched, 0, len(seriesItems))
	for _, it := range seriesItems {
		list = append(list, enriched{
			item: it,
			info: extractEpisodeInfo(it),
		})
	}

	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].info, list[j].info
		if a.Season != b.Season {
			return a.Season < b.Season
		}
		// Put numbered episodes before unnumbered (0) ones
		if (a.Episode > 0) != (b.Episode > 0) {
			return a.Episode > 0
		}
		if a.Episode != b.Episode {
			return a.Episode < b.Episode
		}
		if a.R2Key != b.R2Key {
			return strings.ToLower(a.R2Key) < strings.ToLower(b.R2Key)
		}
		return list[i].item.JellyfinItemID < list[j].item.JellyfinItemID
	})

	// Assign clean sequential fallback numbers if any episode in a season had episode == 0
	maxEpBySeason := map[int]int{}
	for _, e := range list {
		if e.info.Episode > maxEpBySeason[e.info.Season] {
			maxEpBySeason[e.info.Season] = e.info.Episode
		}
	}

	out := make([]EpisodeDTO, 0, len(list))
	for _, e := range list {
		epNum := e.info.Episode
		if epNum <= 0 {
			maxEpBySeason[e.info.Season]++
			epNum = maxEpBySeason[e.info.Season]
		}

		epTitle := e.info.EpisodeTitle
		if epTitle == "" && e.info.R2Key != "" {
			base := path.Base(e.info.R2Key)
			epTitle = strings.TrimSuffix(base, path.Ext(base))
		}
		if epTitle == "" {
			epTitle = fmt.Sprintf("Episodio %d", epNum)
		}

		thumb := e.item.BackdropImageURL
		if thumb == nil {
			thumb = e.item.PrimaryImageURL
		}

		out = append(out, EpisodeDTO{
			JellyfinItemID:  e.item.JellyfinItemID,
			Title:           epTitle,
			SeriesTitle:     e.item.Title,
			Season:          e.info.Season,
			Episode:         epNum,
			Overview:        e.item.Overview,
			DurationSeconds: e.info.DurationSeconds,
			RuntimeTicks:    e.info.RuntimeTicks,
			R2Key:           e.info.R2Key,
			ThumbnailURL:    thumb,
		})
	}
	return out
}

// collapseSeriesCatalog merges multiple episode rows of the same Series into one Series card
// while keeping Movies untouched and preserving display order.
func collapseSeriesCatalog(items []MediaItem) []MediaItem {
	type group struct {
		orderIdx int
		items    []MediaItem
	}

	groups := map[string]*group{}
	order := []string{}

	for _, it := range items {
		k := seriesGroupKey(it)
		g, exists := groups[k]
		if !exists {
			g = &group{orderIdx: len(order)}
			groups[k] = g
			order = append(order, k)
		}
		g.items = append(g.items, it)
	}

	out := make([]MediaItem, 0, len(order))
	for _, k := range order {
		g := groups[k]
		if len(g.items) == 0 {
			continue
		}
		if g.items[0].Type != "Series" {
			item := g.items[0]
			item.Metadata = nil
			out = append(out, item)
			continue
		}

		eps := buildSortedEpisodes(g.items)
		byID := make(map[string]MediaItem, len(g.items))
		seasons := map[int]struct{}{}
		for _, ep := range eps {
			seasons[ep.Season] = struct{}{}
		}
		for _, raw := range g.items {
			byID[raw.JellyfinItemID] = raw
		}

		// Start from the first sorted episode so clicking Play starts at S01E01
		rep := g.items[0]
		if len(eps) > 0 {
			if first, ok := byID[eps[0].JellyfinItemID]; ok {
				rep = first
			}
		}

		// Enrich representative card with the best non-empty metadata across all episodes
		for _, cand := range g.items {
			if (rep.Overview == nil || strings.TrimSpace(*rep.Overview) == "") && cand.Overview != nil && strings.TrimSpace(*cand.Overview) != "" {
				rep.Overview = cand.Overview
			}
			if (rep.PrimaryImageURL == nil || strings.TrimSpace(*rep.PrimaryImageURL) == "") && cand.PrimaryImageURL != nil && strings.TrimSpace(*cand.PrimaryImageURL) != "" {
				rep.PrimaryImageURL = cand.PrimaryImageURL
			}
			if (rep.BackdropImageURL == nil || strings.TrimSpace(*rep.BackdropImageURL) == "") && cand.BackdropImageURL != nil && strings.TrimSpace(*cand.BackdropImageURL) != "" {
				rep.BackdropImageURL = cand.BackdropImageURL
			}
			if (rep.Rating == nil || strings.TrimSpace(*rep.Rating) == "") && cand.Rating != nil && strings.TrimSpace(*cand.Rating) != "" {
				rep.Rating = cand.Rating
			}
			if rep.Year == nil && cand.Year != nil {
				rep.Year = cand.Year
			}
			if len(rep.Genres) == 0 && len(cand.Genres) > 0 {
				rep.Genres = cand.Genres
			}
		}

		rep.EpisodesCount = len(eps)
		rep.SeasonsCount = len(seasons)
		rep.Metadata = nil
		out = append(out, rep)
	}
	return out
}

func (a *API) fetchSeriesEpisodesForItem(ctx context.Context, target MediaItem) ([]EpisodeDTO, error) {
	if target.Type != "Series" {
		return []EpisodeDTO{}, nil
	}
	targetGroup := seriesGroupKey(target)

	rows, err := a.db.Query(ctx,
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog
		 WHERE type = 'Series' AND is_adult = $1`,
		target.IsAdult,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	matched := []MediaItem{}
	for rows.Next() {
		var it MediaItem
		var gRaw, mRaw []byte
		if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err != nil {
			continue
		}
		_ = json.Unmarshal(gRaw, &it.Genres)
		_ = json.Unmarshal(mRaw, &it.Metadata)
		if seriesGroupKey(it) == targetGroup {
			matched = append(matched, it)
		}
	}

	if len(matched) == 0 {
		matched = append(matched, target)
	}

	return buildSortedEpisodes(matched), nil
}

// SeriesEpisodes handles GET /api/stream/{itemId}/episodes
func (a *API) SeriesEpisodes(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "itemId")
	if !itemIDRegex.MatchString(itemID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "Invalid itemId."})
		return
	}

	claims := r.Context().Value(claimsKey).(*auth.Claims)
	access, err := a.loadUserAccess(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"status": "error", "message": "User not found."})
		return
	}
	if !access.IsActive() {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": "Tu cuenta se encuentra suspendida. Contacta al administrador."})
		return
	}

	_, _, isKids, _ := a.resolveProfile(r.Context(), claims.UserID, r)

	var it MediaItem
	var gRaw, mRaw []byte
	err = a.db.QueryRow(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog WHERE jellyfin_item_id = $1`,
		itemID,
	).Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "Contenido no encontrado."})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	_ = json.Unmarshal(gRaw, &it.Genres)
	_ = json.Unmarshal(mRaw, &it.Metadata)

	if allowed, denyMsg := canProfileAccessMedia(access.Permissions, isKids, it.IsAdult, it.Type, it.Rating); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"status": "error", "message": denyMsg})
		return
	}

	episodes, err := a.fetchSeriesEpisodesForItem(r.Context(), it)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "No se pudieron cargar los episodios."})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data": map[string]any{
			"series_id": itemID,
			"title":     it.Title,
			"episodes":  episodes,
		},
	})
}

// AdminListSeries handles GET /api/admin/media/series
func (a *API) AdminListSeries(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(),
		`SELECT jellyfin_item_id, title, overview, year, rating, genres, type, is_adult,
		        metadata->>'PrimaryImageUrl', metadata->>'BackdropImageUrl', metadata
		 FROM media_catalog
		 WHERE type = 'Series'
		 ORDER BY title ASC, synced_at DESC`,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "DB error."})
		return
	}
	defer rows.Close()

	byGroup := map[string][]MediaItem{}
	order := []string{}
	for rows.Next() {
		var it MediaItem
		var gRaw, mRaw []byte
		if err := rows.Scan(&it.JellyfinItemID, &it.Title, &it.Overview, &it.Year, &it.Rating, &gRaw, &it.Type, &it.IsAdult, &it.PrimaryImageURL, &it.BackdropImageURL, &mRaw); err != nil {
			continue
		}
		_ = json.Unmarshal(gRaw, &it.Genres)
		_ = json.Unmarshal(mRaw, &it.Metadata)
		k := seriesGroupKey(it)
		if _, ok := byGroup[k]; !ok {
			order = append(order, k)
		}
		byGroup[k] = append(byGroup[k], it)
	}

	out := make([]AdminSeriesSummary, 0, len(order))
	for _, k := range order {
		items := byGroup[k]
		eps := buildSortedEpisodes(items)
		seasons := map[int]int{}
		latestSeason := 1
		for _, ep := range eps {
			if ep.Season > latestSeason {
				latestSeason = ep.Season
			}
			if ep.Episode > seasons[ep.Season] {
				seasons[ep.Season] = ep.Episode
			}
		}

		rep := items[0]
		folder := extractSeriesFolder(rep)
		if folder == "" {
			if rep.Year != nil && *rep.Year > 0 {
				folder = fmt.Sprintf("%s (%d)", rep.Title, *rep.Year)
			} else {
				folder = rep.Title
			}
		}
		var poster *string
		for _, c := range items {
			if c.PrimaryImageURL != nil && *c.PrimaryImageURL != "" {
				poster = c.PrimaryImageURL
				break
			}
		}

		repID := rep.JellyfinItemID
		if len(eps) > 0 {
			repID = eps[0].JellyfinItemID
		}

		seasonNext := make(map[int]int, len(seasons))
		for sNum, maxEp := range seasons {
			seasonNext[sNum] = maxEp + 1
		}

		out = append(out, AdminSeriesSummary{
			ItemID:            repID,
			Title:             rep.Title,
			Year:              rep.Year,
			FolderName:        folder,
			EpisodesCount:     len(eps),
			SeasonsCount:      len(seasons),
			LatestSeason:      latestSeason,
			NextEpisode:       seasons[latestSeason] + 1,
			SeasonNextEpisode: seasonNext,
			IsAdult:           rep.IsAdult,
			PosterURL:         poster,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   out,
	})
}
