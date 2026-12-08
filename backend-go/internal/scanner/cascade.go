package scanner

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// NamedProvider pairs a MetadataProvider with a stable source identifier.
type NamedProvider struct {
	Name     string
	Provider MetadataProvider
}

// CascadeProvider queries metadata providers in priority order and merges missing fields.
type CascadeProvider struct {
	Providers []NamedProvider
}

func NewCascadeProvider(providers ...NamedProvider) *CascadeProvider {
	return &CascadeProvider{Providers: providers}
}

func (c *CascadeProvider) Lookup(ctx context.Context, mediaType, title string, year int) (*TMDBMetadata, error) {
	if c == nil || len(c.Providers) == 0 {
		return nil, nil
	}

	var acc *TMDBMetadata
	var sources []string
	var warnings []string

	for _, entry := range c.Providers {
		if entry.Provider == nil {
			continue
		}
		providerName := strings.TrimSpace(entry.Name)
		if providerName == "" {
			providerName = "provider"
		}

		meta, err := entry.Provider.Lookup(ctx, mediaType, title, year)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s lookup failed: %v", providerName, err))
			continue
		}
		if meta == nil {
			continue
		}
		if len(meta.Warnings) > 0 {
			warnings = append(warnings, meta.Warnings...)
		}

		if acc == nil {
			acc = &TMDBMetadata{}
		}
		contributed := mergeMetadata(acc, meta)
		if contributed {
			src := providerName
			if entry.Name == "" && strings.TrimSpace(meta.Source) != "" {
				src = strings.TrimSpace(meta.Source)
			}
			sources = appendUnique(sources, src)
		}

		if isMetadataComplete(acc) {
			break
		}
	}

	if acc == nil || len(sources) == 0 {
		if len(warnings) > 0 {
			return nil, errors.New(strings.Join(warnings, "; "))
		}
		return nil, nil
	}

	acc.Sources = sources
	acc.Warnings = warnings
	if acc.Source == "" && len(sources) > 0 {
		acc.Source = sources[0]
	}
	return acc, nil
}

func mergeMetadata(dst, src *TMDBMetadata) bool {
	if dst == nil || src == nil {
		return false
	}

	contributed := false
	if dst.Title == "" && strings.TrimSpace(src.Title) != "" {
		dst.Title = strings.TrimSpace(src.Title)
		contributed = true
	}
	if dst.Overview == "" && strings.TrimSpace(src.Overview) != "" {
		dst.Overview = strings.TrimSpace(src.Overview)
		contributed = true
	}
	if dst.Year == 0 && src.Year > 0 {
		dst.Year = src.Year
		contributed = true
	}
	if dst.Rating == "" && strings.TrimSpace(src.Rating) != "" {
		dst.Rating = strings.TrimSpace(src.Rating)
		contributed = true
	}
	if len(dst.Genres) == 0 && len(src.Genres) > 0 {
		if cleaned := cleanStringList(src.Genres); len(cleaned) > 0 {
			dst.Genres = cleaned
			contributed = true
		}
	}
	if dst.PrimaryImageURL == "" && strings.TrimSpace(src.PrimaryImageURL) != "" {
		dst.PrimaryImageURL = strings.TrimSpace(src.PrimaryImageURL)
		contributed = true
	}
	if dst.BackdropImageURL == "" && strings.TrimSpace(src.BackdropImageURL) != "" {
		dst.BackdropImageURL = strings.TrimSpace(src.BackdropImageURL)
		contributed = true
	}
	if dst.TMDBID == 0 && src.TMDBID > 0 {
		dst.TMDBID = src.TMDBID
		contributed = true
	}
	if dst.IMDbID == "" && strings.TrimSpace(src.IMDbID) != "" {
		dst.IMDbID = strings.TrimSpace(src.IMDbID)
		contributed = true
	}
	if dst.VoteAverage == 0 && src.VoteAverage > 0 {
		dst.VoteAverage = src.VoteAverage
		contributed = true
	}
	if dst.RuntimeMinutes == 0 && src.RuntimeMinutes > 0 {
		dst.RuntimeMinutes = src.RuntimeMinutes
		contributed = true
	}
	return contributed
}

func isMetadataComplete(m *TMDBMetadata) bool {
	if m == nil {
		return false
	}
	return m.Overview != "" &&
		len(m.Genres) > 0 &&
		m.PrimaryImageURL != "" &&
		m.BackdropImageURL != "" &&
		m.Rating != ""
}

func appendUnique(list []string, val string) []string {
	val = strings.TrimSpace(val)
	if val == "" {
		return list
	}
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	return append(list, val)
}

func cleanStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
