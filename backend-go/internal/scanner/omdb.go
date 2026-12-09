package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultOMDBBaseURL = "https://www.omdbapi.com"

type OMDBClient struct {
	APIKey     string
	BaseURL    string
	HTTPClient *http.Client
}

func NewOMDBClient(apiKey string) *OMDBClient {
	return &OMDBClient{
		APIKey:     strings.TrimSpace(apiKey),
		BaseURL:    defaultOMDBBaseURL,
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *OMDBClient) baseURL() string {
	if strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	}
	return defaultOMDBBaseURL
}

func (c *OMDBClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

type omdbResponse struct {
	Response   string `json:"Response"`
	Error      string `json:"Error"`
	Title      string `json:"Title"`
	Year       string `json:"Year"`
	Rated      string `json:"Rated"`
	Runtime    string `json:"Runtime"`
	Genre      string `json:"Genre"`
	Plot       string `json:"Plot"`
	Poster     string `json:"Poster"`
	IMDbRating string `json:"imdbRating"`
	IMDbID     string `json:"imdbID"`
}

// Lookup queries OMDb for a movie or series and maps non-"N/A" fields into TMDBMetadata.
func (c *OMDBClient) Lookup(ctx context.Context, mediaType, title string, year int) (*TMDBMetadata, error) {
	if c == nil || strings.TrimSpace(c.APIKey) == "" || strings.TrimSpace(title) == "" {
		return nil, nil
	}

	omdbType := "movie"
	if strings.EqualFold(mediaType, "Series") || strings.EqualFold(mediaType, "show") {
		omdbType = "series"
	}

	params := url.Values{}
	params.Set("apikey", strings.TrimSpace(c.APIKey))
	params.Set("t", strings.TrimSpace(title))
	params.Set("type", omdbType)
	params.Set("plot", "full")
	if year > 0 {
		params.Set("y", strconv.Itoa(year))
	}

	rawURL := c.baseURL() + "/?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, sanitizeHTTPTransportError("omdb", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, sanitizeHTTPTransportError("omdb", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("omdb request failed with status %d", resp.StatusCode)
	}

	var data omdbResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(data.Response), "True") {
		return nil, nil
	}

	var genres []string
	if rawGenres := cleanOMDBValue(data.Genre); rawGenres != "" {
		for _, part := range strings.Split(rawGenres, ",") {
			if g := cleanOMDBValue(part); g != "" {
				genres = append(genres, g)
			}
		}
	}

	var voteAverage float64
	if rawRating := cleanOMDBValue(data.IMDbRating); rawRating != "" {
		if parsed, err := strconv.ParseFloat(rawRating, 64); err == nil && parsed > 0 {
			voteAverage = parsed
		}
	}

	resolvedYear := extractYearFromDate(cleanOMDBValue(data.Year))
	if resolvedYear == 0 {
		resolvedYear = year
	}

	runtimeMin := parseOMDBRuntimeMinutes(cleanOMDBValue(data.Runtime))

	return &TMDBMetadata{
		Source:          "omdb",
		IMDbID:          cleanOMDBValue(data.IMDbID),
		Title:           cleanOMDBValue(data.Title),
		Overview:        cleanOMDBValue(data.Plot),
		Year:            resolvedYear,
		Rating:          cleanOMDBValue(data.Rated),
		VoteAverage:     voteAverage,
		RuntimeMinutes:  runtimeMin,
		Genres:          genres,
		PrimaryImageURL: cleanOMDBValue(data.Poster),
	}, nil
}

func parseOMDBRuntimeMinutes(raw string) int {
	if raw == "" {
		return 0
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(fields[0]))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func cleanOMDBValue(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || strings.EqualFold(v, "N/A") {
		return ""
	}
	return v
}
