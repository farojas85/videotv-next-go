package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrJellyfinNotConfigured = errors.New("jellyfin server url and api key are required")

type JellyfinSyncSummary struct {
	Total  int      `json:"total"`
	Synced int      `json:"synced"`
	Failed int      `json:"failed"`
	Errors []string `json:"errors,omitempty"`
}

// JellyfinSyncer pulls Movies and Series from the Jellyfin REST API into CatalogStore.
type JellyfinSyncer struct {
	ServerURL  string
	APIKey     string
	HTTPClient *http.Client
	Store      CatalogStore
}

func NewJellyfinSyncer(serverURL, apiKey string, store CatalogStore) *JellyfinSyncer {
	return &JellyfinSyncer{
		ServerURL:  strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		APIKey:     strings.TrimSpace(apiKey),
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
		Store:      store,
	}
}

type jellyfinItemsResponse struct {
	Items []jellyfinItem `json:"Items"`
}

type jellyfinItem struct {
	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	Overview          string            `json:"Overview"`
	ProductionYear    int               `json:"ProductionYear"`
	OfficialRating    string            `json:"OfficialRating"`
	Genres            []string          `json:"Genres"`
	Type              string            `json:"Type"`
	Path              string            `json:"Path"`
	ImageTags         map[string]string `json:"ImageTags"`
	BackdropImageTags []string          `json:"BackdropImageTags"`
	ProviderIds       map[string]string `json:"ProviderIds"`
}

func (s *JellyfinSyncer) Sync(ctx context.Context) (*JellyfinSyncSummary, error) {
	if s == nil {
		return nil, ErrJellyfinNotConfigured
	}
	baseURL := strings.TrimRight(strings.TrimSpace(s.ServerURL), "/")
	apiKey := strings.TrimSpace(s.APIKey)
	if baseURL == "" || apiKey == "" {
		return nil, ErrJellyfinNotConfigured
	}
	if s.Store == nil {
		return nil, errors.New("catalog store is nil")
	}

	client := s.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	params := url.Values{}
	params.Set("Recursive", "true")
	params.Set("IncludeItemTypes", "Movie,Series")
	params.Set("Fields", "Overview,Genres,Path,ProductionYear,OfficialRating,ProviderIds")

	endpoint := baseURL + "/Items?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build jellyfin request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf(`MediaBrowser Token="%s"`, apiKey))

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jellyfin request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jellyfin returned HTTP %d", resp.StatusCode)
	}

	var payload jellyfinItemsResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode jellyfin response: %w", err)
	}

	summary := &JellyfinSyncSummary{
		Total: len(payload.Items),
	}

	for _, item := range payload.Items {
		rawID := strings.TrimSpace(item.ID)
		if rawID == "" {
			summary.Failed++
			summary.Errors = append(summary.Errors, fmt.Sprintf("%s: missing jellyfin item id", item.Name))
			continue
		}

		itemID := rawID
		if len(itemID) > 32 {
			itemID = itemID[:32]
		}

		mediaType := "Movie"
		if strings.EqualFold(strings.TrimSpace(item.Type), "Series") {
			mediaType = "Series"
		}

		metadata := map[string]any{
			"MetadataSources": []string{"jellyfin"},
		}
		if p := strings.TrimSpace(item.Path); p != "" {
			metadata["Path"] = p
		}
		if item.ImageTags != nil && strings.TrimSpace(item.ImageTags["Primary"]) != "" {
			metadata["PrimaryImageUrl"] = fmt.Sprintf("%s/Items/%s/Images/Primary", baseURL, rawID)
		}
		if len(item.BackdropImageTags) > 0 {
			metadata["BackdropImageUrl"] = fmt.Sprintf("%s/Items/%s/Images/Backdrop/0", baseURL, rawID)
		}
		if tmdbID := lookupProviderID(item.ProviderIds, "Tmdb"); tmdbID != "" {
			metadata["TmdbId"] = tmdbID
		}
		if imdbID := lookupProviderID(item.ProviderIds, "Imdb"); imdbID != "" {
			metadata["ImdbId"] = imdbID
		}

		lowerPath := strings.ToLower(strings.TrimSpace(item.Path))
		isAdult := strings.HasPrefix(lowerPath, "adult/") || strings.Contains(lowerPath, "/adult/")

		record := CatalogRecord{
			ItemID:   itemID,
			Title:    strings.TrimSpace(item.Name),
			Overview: strings.TrimSpace(item.Overview),
			Year:     item.ProductionYear,
			Rating:   strings.TrimSpace(item.OfficialRating),
			Genres:   item.Genres,
			Type:     mediaType,
			IsAdult:  isAdult,
			Metadata: metadata,
		}

		if err := s.Store.UpsertMedia(ctx, record); err != nil {
			summary.Failed++
			summary.Errors = append(summary.Errors, fmt.Sprintf("%s (%s): %v", record.Title, record.ItemID, err))
			continue
		}
		summary.Synced++
	}

	return summary, nil
}

func lookupProviderID(ids map[string]string, target string) string {
	for k, v := range ids {
		if strings.EqualFold(k, target) {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}
