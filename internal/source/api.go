package source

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

const (
	bangumiPath = "/api/v1/bangumi"
	pageSize    = "100"
)

// Pin all pages of a read to the origin selected at its start.
func (c *Client) readJSON(ctx context.Context, origin *url.URL, path string, query url.Values, result any) (*url.URL, error) {
	endpoint := origin.ResolveReference(&url.URL{Path: path, RawQuery: query.Encode()})
	body, base, err := c.get(ctx, endpoint.String(), maxDocumentBytes)
	if err != nil {
		var status *HTTPError
		if errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		return nil, err
	}
	if err := json.Unmarshal(body, result); err != nil {
		return nil, fmt.Errorf("%w: decoding %s: %v", ErrStructure, path, err)
	}
	return base, nil
}

type apiPage[T any] struct {
	Items           []T
	Page            int
	PageSize        int
	Total           *int
	HasMore         *bool
	CacheKeyVersion string
}

func (p apiPage[T]) validate(page, offset int) error {
	if p.Items == nil || p.Total == nil || p.HasMore == nil || p.Page != page || p.PageSize < 0 || *p.Total < offset {
		return fmt.Errorf("%w: invalid metadata for page %d", ErrStructure, page)
	}
	remaining := *p.Total - offset
	if (remaining > 0 && p.PageSize == 0) || len(p.Items) != min(remaining, p.PageSize) || *p.HasMore != (remaining > len(p.Items)) {
		return fmt.Errorf("%w: inconsistent item count on page %d", ErrStructure, page)
	}
	return nil
}

// The API may cap pageSize below the requested size. Use its actual page
// boundaries and reject a change of snapshot before publishing any results.
func readPages[T any](ctx context.Context, c *Client, origin *url.URL, path string, query url.Values, consume func(*url.URL, []T) error) error {
	const maxItems = 128000
	query.Set("pageSize", pageSize)
	var total, offset, size int
	var version string
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		var result apiPage[T]
		base, err := c.readJSON(ctx, origin, path, query, &result)
		if err != nil {
			return err
		}
		if err := result.validate(page, offset); err != nil {
			return err
		}
		if page == 1 {
			total, size, version = *result.Total, result.PageSize, result.CacheKeyVersion
			if total > maxItems {
				return ErrResponseTooLarge
			}
		} else if total != *result.Total || version != result.CacheKeyVersion || size != result.PageSize {
			return fmt.Errorf("%w: result changed on page %d", ErrStructure, page)
		}
		if err := consume(base, result.Items); err != nil {
			return err
		}
		offset += len(result.Items)
		if !*result.HasMore {
			return nil
		}
	}
}

type apiAnime struct {
	ID                                          json.Number
	Title, Type, DayOfWeek, CoverURL, StartDate string
}

func (a apiAnime) anime(base *url.URL) (Anime, error) {
	title := clean(a.Title)
	if !isNumericID(a.ID.String()) || title == "" {
		return Anime{}, fmt.Errorf("%w: invalid bangumi %q", ErrStructure, a.ID)
	}
	cover, err := absoluteURL(base, a.CoverURL)
	if err != nil {
		return Anime{}, err
	}
	day := weekdayMap[a.DayOfWeek]
	if a.Type == "剧场版" || a.Type == "OVA" {
		day = ""
	}
	result := Anime{ID: a.ID.String(), Title: title, Day: day, Cover: cover}
	date, _, _ := strings.Cut(a.StartDate, "T")
	if start, err := time.Parse(time.DateOnly, date); err == nil {
		result.BroadcastStart = start.Format("1/2/2006")
	}
	return result, nil
}

func (c *Client) Catalog(ctx context.Context, year int, season string) ([]Anime, error) {
	s, ok := seasonMap[strings.ToLower(strings.TrimSpace(season))]
	if !ok || year < 1900 || year > 9999 {
		return nil, fmt.Errorf("mikan: invalid catalog year or season")
	}
	origin, err := c.target()
	if err != nil {
		return nil, err
	}
	query := url.Values{"year": {strconv.Itoa(year)}, "season": {s}}
	items := make([]Anime, 0)
	seen := make(map[string]bool)
	err = readPages(ctx, c, origin, bangumiPath, query, func(base *url.URL, rows []apiAnime) error {
		for _, row := range rows {
			anime, err := row.anime(base)
			if err != nil {
				return err
			}
			if !seen[anime.ID] {
				seen[anime.ID] = true
				items = append(items, anime)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

type searchHit struct {
	BangumiID    json.Number
	BangumiTitle string
}

// Search groups matching releases by show. Unlinked releases have bangumiId 0.
func (c *Client) Search(ctx context.Context, query string) ([]Anime, error) {
	return c.SearchProgress(ctx, query, nil)
}

// SearchProgress reports validated page prefixes; only its return value is complete.
func (c *Client) SearchProgress(ctx context.Context, query string, onPage func([]Anime)) ([]Anime, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, fmt.Errorf("mikan: empty search query")
	}
	origin, err := c.target()
	if err != nil {
		return nil, err
	}
	items := make([]Anime, 0)
	seen := make(map[string]bool)
	err = readPages(ctx, c, origin, "/api/v1/search", url.Values{"q": {trimmed}}, func(_ *url.URL, hits []searchHit) error {
		for _, hit := range hits {
			id := hit.BangumiID.String()
			if id == "0" {
				continue
			}
			if !isNumericID(id) {
				return fmt.Errorf("%w: invalid search result", ErrStructure)
			}
			if seen[id] {
				continue
			}
			title := clean(hit.BangumiTitle)
			if title == "" {
				return fmt.Errorf("%w: missing title for bangumi %s", ErrStructure, id)
			}
			seen[id] = true
			items = append(items, Anime{ID: id, Title: title})
		}
		if onPage != nil && ctx.Err() == nil {
			onPage(append([]Anime(nil), items...))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

type apiDetail struct {
	apiAnime
	Description, OfficialHomePage, BangumiURL string
	SubtitleGroups                            []struct {
		ID           json.Number
		Name         string
		EpisodeCount *int
	}
}

// Metadata resolves a search hit without requesting episode previews.
func (c *Client) Metadata(ctx context.Context, animeID string) (Detail, error) {
	if !isNumericID(animeID) {
		return Detail{}, fmt.Errorf("mikan: invalid anime ID")
	}
	origin, err := c.target()
	if err != nil {
		return Detail{}, err
	}
	return c.metadata(ctx, origin, animeID)
}

// PosterURL resolves a search hit without requesting episode previews.
func (c *Client) PosterURL(ctx context.Context, animeID string) (string, error) {
	detail, err := c.Metadata(ctx, animeID)
	if err != nil {
		return "", err
	}
	return detail.Anime.Cover, nil
}

func (c *Client) metadata(ctx context.Context, origin *url.URL, animeID string) (Detail, error) {
	var data apiDetail
	base, err := c.readJSON(ctx, origin, bangumiPath+"/"+animeID, nil, &data)
	if err != nil {
		return Detail{}, err
	}
	anime, err := data.anime(base)
	if err != nil {
		return Detail{}, err
	}
	if anime.ID != animeID || data.SubtitleGroups == nil {
		return Detail{}, fmt.Errorf("%w: invalid detail for %s", ErrStructure, animeID)
	}
	anime.Summary = clean(data.Description)
	if u, err := httpURL(data.OfficialHomePage); err == nil {
		anime.OfficialURL = u.String()
	}
	if u, err := httpURL(data.BangumiURL); err == nil {
		anime.BangumiURL = u.String()
	}
	groups := make([]Group, 0, len(data.SubtitleGroups))
	seen := make(map[string]bool)
	for _, g := range data.SubtitleGroups {
		name := clean(g.Name)
		id := g.ID.String()
		if !isNumericID(id) || name == "" || seen[id] || g.EpisodeCount == nil || *g.EpisodeCount < 0 {
			return Detail{}, fmt.Errorf("%w: invalid subtitle group %q", ErrStructure, id)
		}
		seen[id] = true
		groups = append(groups, Group{ID: id, Name: name, Count: *g.EpisodeCount, Preview: []Resource{}})
	}
	return Detail{Anime: anime, Groups: groups}, nil
}
