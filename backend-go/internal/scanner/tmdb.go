package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func sanitizeHTTPTransportError(provider string, err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return fmt.Errorf("%s request failed: %v", provider, ue.Err)
	}
	return fmt.Errorf("%s request failed", provider)
}

const (
	defaultTMDBBaseURL      = "https://api.themoviedb.org/3"
	defaultTMDBImageBaseURL = "https://image.tmdb.org/t/p"
	defaultTMDBLanguage     = "es-MX"
	fallbackTMDBLanguage    = "en-US"
)

type TMDBClient struct {
	APIKey       string
	Language     string
	BaseURL      string
	ImageBaseURL string
	HTTPClient   *http.Client
}

type TMDBMetadata struct {
	TMDBID           int      `json:"tmdb_id"`
	IMDbID           string   `json:"imdb_id,omitempty"`
	Source           string   `json:"source,omitempty"`
	Sources          []string `json:"sources,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	Title            string   `json:"title"`
	Overview         string   `json:"overview"`
	Year             int      `json:"year"`
	Rating           string   `json:"rating"`
	VoteAverage      float64  `json:"vote_average"`
	RuntimeMinutes   int      `json:"runtime_minutes,omitempty"`
	Genres           []string `json:"genres"`
	PrimaryImageURL  string   `json:"primary_image_url"`
	BackdropImageURL string   `json:"backdrop_image_url"`
}

func NewTMDBClient(apiKey, language string) *TMDBClient {
	if strings.TrimSpace(language) == "" {
		language = defaultTMDBLanguage
	}
	return &TMDBClient{
		APIKey:       strings.TrimSpace(apiKey),
		Language:     strings.TrimSpace(language),
		BaseURL:      defaultTMDBBaseURL,
		ImageBaseURL: defaultTMDBImageBaseURL,
		HTTPClient:   &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *TMDBClient) baseURL() string {
	if strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultTMDBBaseURL
}

func (c *TMDBClient) imageBaseURL() string {
	if strings.TrimSpace(c.ImageBaseURL) != "" {
		return strings.TrimRight(c.ImageBaseURL, "/")
	}
	return defaultTMDBImageBaseURL
}

func (c *TMDBClient) language() string {
	if strings.TrimSpace(c.Language) != "" {
		return strings.TrimSpace(c.Language)
	}
	return defaultTMDBLanguage
}

func (c *TMDBClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

type tmdbSearchResponse struct {
	Results []struct {
		ID           int     `json:"id"`
		Title        string  `json:"title"`
		Name         string  `json:"name"`
		Overview     string  `json:"overview"`
		ReleaseDate  string  `json:"release_date"`
		FirstAirDate string  `json:"first_air_date"`
		PosterPath   string  `json:"poster_path"`
		BackdropPath string  `json:"backdrop_path"`
		VoteAverage  float64 `json:"vote_average"`
	} `json:"results"`
}

type tmdbDetailResponse struct {
	ID           int     `json:"id"`
	Title        string  `json:"title"`
	Name         string  `json:"name"`
	Overview     string  `json:"overview"`
	ReleaseDate  string  `json:"release_date"`
	FirstAirDate string  `json:"first_air_date"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	VoteAverage    float64 `json:"vote_average"`
	Runtime        int     `json:"runtime"`
	EpisodeRunTime []int   `json:"episode_run_time"`
	Adult          bool    `json:"adult"`
	Genres       []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
	ReleaseDates *struct {
		Results []struct {
			ISO3166_1    string `json:"iso_3166_1"`
			ReleaseDates []struct {
				Certification string `json:"certification"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates,omitempty"`
	ContentRatings *struct {
		Results []struct {
			ISO3166_1 string `json:"iso_3166_1"`
			Rating    string `json:"rating"`
		} `json:"results"`
	} `json:"content_ratings,omitempty"`
}

// Lookup searches TMDB for a movie or series and fetches full details including genres and overview.
func (c *TMDBClient) Lookup(ctx context.Context, mediaType, title string, year int) (*TMDBMetadata, error) {
	if c == nil || strings.TrimSpace(c.APIKey) == "" || strings.TrimSpace(title) == "" {
		return nil, nil
	}

	isSeries := strings.EqualFold(mediaType, "Series") || strings.EqualFold(mediaType, "show")
	searchPath := "/search/movie"
	detailPrefix := "/movie/"
	yearParam := "year"
	if isSeries {
		searchPath = "/search/tv"
		detailPrefix = "/tv/"
		yearParam = "first_air_date_year"
	}

	params := url.Values{}
	params.Set("api_key", c.APIKey)
	params.Set("query", strings.TrimSpace(title))
	params.Set("language", c.language())
	if year > 0 {
		params.Set(yearParam, strconv.Itoa(year))
	}

	var searchResp tmdbSearchResponse
	if err := c.getJSON(ctx, c.baseURL()+searchPath+"?"+params.Encode(), &searchResp); err != nil {
		return nil, err
	}
	if len(searchResp.Results) == 0 {
		return nil, nil
	}

	top := searchResp.Results[0]
	detailParams := url.Values{}
	detailParams.Set("api_key", c.APIKey)
	detailParams.Set("language", c.language())

	var detail tmdbDetailResponse
	if err := c.getJSON(ctx, fmt.Sprintf("%s%s%d?%s", c.baseURL(), detailPrefix, top.ID, detailParams.Encode()), &detail); err != nil {
		return nil, err
	}

	overview := strings.TrimSpace(detail.Overview)
	if overview == "" && !strings.EqualFold(c.language(), fallbackTMDBLanguage) {
		enParams := url.Values{}
		enParams.Set("api_key", c.APIKey)
		enParams.Set("language", fallbackTMDBLanguage)
		var enDetail tmdbDetailResponse
		if err := c.getJSON(ctx, fmt.Sprintf("%s%s%d?%s", c.baseURL(), detailPrefix, top.ID, enParams.Encode()), &enDetail); err == nil {
			if strings.TrimSpace(enDetail.Overview) != "" {
				overview = strings.TrimSpace(enDetail.Overview)
			}
		}
	}

	resolvedTitle := strings.TrimSpace(detail.Title)
	if resolvedTitle == "" {
		resolvedTitle = strings.TrimSpace(detail.Name)
	}
	if resolvedTitle == "" {
		resolvedTitle = strings.TrimSpace(top.Title)
	}
	if resolvedTitle == "" {
		resolvedTitle = strings.TrimSpace(top.Name)
	}

	dateStr := detail.ReleaseDate
	if dateStr == "" {
		dateStr = detail.FirstAirDate
	}
	if dateStr == "" {
		dateStr = top.ReleaseDate
	}
	if dateStr == "" {
		dateStr = top.FirstAirDate
	}
	resolvedYear := extractYearFromDate(dateStr)
	if resolvedYear == 0 {
		resolvedYear = year
	}

	genres := make([]string, 0, len(detail.Genres))
	for _, g := range detail.Genres {
		if name := strings.TrimSpace(g.Name); name != "" {
			genres = append(genres, name)
		}
	}

	posterPath := detail.PosterPath
	if posterPath == "" {
		posterPath = top.PosterPath
	}
	backdropPath := detail.BackdropPath
	if backdropPath == "" {
		backdropPath = top.BackdropPath
	}

	var primaryURL, backdropURL string
	if posterPath != "" {
		primaryURL = c.imageBaseURL() + "/w500" + posterPath
	}
	if backdropPath != "" {
		backdropURL = c.imageBaseURL() + "/w1280" + backdropPath
	}

	voteAvg := detail.VoteAverage
	if voteAvg == 0 {
		voteAvg = top.VoteAverage
	}

	rating := extractCertification(detail)
	if rating == "" && voteAvg > 0 {
		rating = fmt.Sprintf("%.1f", voteAvg)
	}

	runtimeMin := detail.Runtime
	if runtimeMin <= 0 && len(detail.EpisodeRunTime) > 0 {
		for _, rt := range detail.EpisodeRunTime {
			if rt > 0 {
				runtimeMin = rt
				break
			}
		}
	}

	return &TMDBMetadata{
		TMDBID:           detail.ID,
		Source:           "tmdb",
		Title:            resolvedTitle,
		Overview:         overview,
		Year:             resolvedYear,
		Rating:           rating,
		VoteAverage:      voteAvg,
		RuntimeMinutes:   runtimeMin,
		Genres:           genres,
		PrimaryImageURL:  primaryURL,
		BackdropImageURL: backdropURL,
	}, nil
}

func (c *TMDBClient) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return sanitizeHTTPTransportError("tmdb", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return sanitizeHTTPTransportError("tmdb", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("tmdb request failed with status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func extractYearFromDate(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return y
}

func extractCertification(d tmdbDetailResponse) string {
	if d.ReleaseDates != nil {
		for _, pref := range []string{"US", "MX"} {
			for _, r := range d.ReleaseDates.Results {
				if strings.EqualFold(r.ISO3166_1, pref) {
					for _, rd := range r.ReleaseDates {
						if cert := strings.TrimSpace(rd.Certification); cert != "" {
							return cert
						}
					}
				}
			}
		}
	}
	if d.ContentRatings != nil {
		for _, pref := range []string{"US", "MX"} {
			for _, r := range d.ContentRatings.Results {
				if strings.EqualFold(r.ISO3166_1, pref) {
					if cert := strings.TrimSpace(r.Rating); cert != "" {
						return cert
					}
				}
			}
		}
	}
	return ""
}
