package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type apiEpisode struct {
	BangumiID, SubtitleGroupID                                        json.Number
	Hash, Title, Size, PublishedAt, MagnetURL, TorrentURL, EpisodeURL string
}

// Mikan advertises HTTP links even on HTTPS. Resolve its own paths against
// the selected line, just like relative links in the feed.
func apiPath(raw string) string {
	for _, origin := range []string{"http://mikanani.me", "https://mikanani.me", "http://mikanime.tv", "https://mikanime.tv"} {
		if path, ok := strings.CutPrefix(raw, origin); ok && isCleanRootRelativePath(path) {
			return path
		}
	}
	return raw
}

func (e apiEpisode) resource(base *url.URL, animeID, groupID string) (Resource, error) {
	// The numeric release ID is internal to the API. RSS and saved subscriptions
	// identify this same release by the hash in the episode link.
	id := asciiLowerIfNeeded(e.Hash)
	title := strings.TrimSpace(e.Title)
	published := strings.TrimSpace(e.PublishedAt)
	if e.BangumiID.String() != animeID || e.SubtitleGroupID.String() != groupID || !isHashID(id) || title == "" || published == "" {
		return Resource{}, fmt.Errorf("%w: invalid episode for %s/%s", ErrStructure, animeID, groupID)
	}
	if e.EpisodeURL != "" {
		linked, err := idFromURL(apiPath(e.EpisodeURL), "/Home/Episode/")
		if err != nil || !strings.EqualFold(linked, id) {
			return Resource{}, fmt.Errorf("%w: mismatched episode link", ErrStructure)
		}
	}
	if !episodeMagnetMatches(e.MagnetURL, id) {
		return Resource{}, fmt.Errorf("%w: mismatched episode magnet", ErrStructure)
	}
	size, err := parseSize(clean(e.Size))
	if err != nil {
		return Resource{}, fmt.Errorf("%w: %v", ErrStructure, err)
	}
	torrent, err := episodeTorrentURL(base, apiPath(e.TorrentURL), id)
	if err != nil {
		return Resource{}, err
	}
	return Resource{ID: id, Title: title, Published: published, Size: size, Magnet: e.MagnetURL, TorrentURL: torrent}, nil
}

func episodesPath(animeID string) string { return bangumiPath + "/" + animeID + "/episodes" }

func (c *Client) Detail(ctx context.Context, animeID string) (Detail, error) {
	if !isNumericID(animeID) {
		return Detail{}, fmt.Errorf("mikan: invalid anime ID")
	}
	origin, err := c.target()
	if err != nil {
		return Detail{}, err
	}
	result, err := c.metadata(ctx, origin, animeID)
	if err != nil || len(result.Groups) == 0 {
		return result, err
	}
	return c.detailWithMetadata(ctx, origin, result)
}

// DetailWithMetadata fills previews from previously validated metadata.
func (c *Client) DetailWithMetadata(ctx context.Context, metadata Detail) (Detail, error) {
	if !isNumericID(metadata.Anime.ID) || clean(metadata.Anime.Title) == "" || metadata.Groups == nil {
		return Detail{}, fmt.Errorf("%w: invalid cached metadata", ErrStructure)
	}
	origin, err := c.target()
	if err != nil {
		return Detail{}, err
	}
	groups := make([]Group, len(metadata.Groups))
	seen := make(map[string]bool, len(metadata.Groups))
	for i, g := range metadata.Groups {
		name := clean(g.Name)
		if !isNumericID(g.ID) || name == "" || g.Count < 0 || seen[g.ID] {
			return Detail{}, fmt.Errorf("%w: invalid cached subtitle group %q", ErrStructure, g.ID)
		}
		seen[g.ID] = true
		groups[i] = Group{ID: g.ID, Name: name, Count: g.Count, Preview: []Resource{}}
	}
	metadata.Groups = groups
	if len(metadata.Groups) == 0 {
		return metadata, nil
	}
	return c.detailWithMetadata(ctx, origin, metadata)
}

func (c *Client) detailWithMetadata(ctx context.Context, origin *url.URL, result Detail) (Detail, error) {
	animeID := result.Anime.ID
	// A single recent page supplies the version picker without a request per group.
	groups := make(map[string]*Group, len(result.Groups))
	for i := range result.Groups {
		group := &result.Groups[i]
		groups[group.ID] = group
	}
	var recent apiPage[apiEpisode]
	base, err := c.readJSON(ctx, origin, episodesPath(animeID), url.Values{"page": {"1"}, "pageSize": {pageSize}}, &recent)
	if err != nil {
		return Detail{}, err
	}
	if err := recent.validate(1, 0); err != nil {
		return Detail{}, err
	}
	seen := make(map[string]bool, len(recent.Items))
	for _, e := range recent.Items {
		group := groups[e.SubtitleGroupID.String()]
		if group == nil {
			return Detail{}, fmt.Errorf("%w: unknown preview group %q", ErrStructure, e.SubtitleGroupID)
		}
		row, err := e.resource(base, animeID, group.ID)
		if err != nil {
			return Detail{}, err
		}
		if seen[row.ID] {
			return Detail{}, fmt.Errorf("%w: duplicate preview %s", ErrStructure, row.ID)
		}
		seen[row.ID] = true
		group.Preview = append(group.Preview, row)
	}
	for _, group := range groups {
		if len(group.Preview) != group.Count {
			group.Count = -1
		}
	}
	return result, nil
}

func (c *Client) History(ctx context.Context, animeID, groupID string) ([]Resource, error) {
	if !isNumericID(animeID) || !isNumericID(groupID) {
		return nil, fmt.Errorf("mikan: invalid anime or subtitle group ID")
	}
	origin, err := c.target()
	if err != nil {
		return nil, err
	}
	items := make([]Resource, 0)
	seen := make(map[string]bool)
	query := url.Values{"subtitleGroupId": {groupID}}
	err = readPages(ctx, c, origin, episodesPath(animeID), query, func(base *url.URL, episodes []apiEpisode) error {
		for _, e := range episodes {
			row, err := e.resource(base, animeID, groupID)
			if err != nil {
				return err
			}
			if seen[row.ID] {
				return fmt.Errorf("%w: duplicate episode %s", ErrStructure, row.ID)
			}
			seen[row.ID] = true
			items = append(items, row)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
	}
	if len(items) > 0 {
		return items, nil
	}

	// Unknown groups also produce a well-formed empty page.
	detail, err := c.metadata(ctx, origin, animeID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
	}
	for _, group := range detail.Groups {
		if group.ID == groupID {
			if group.Count != 0 {
				return nil, fmt.Errorf("%w: empty page for a nonempty group", ErrIncompleteHistory)
			}
			return items, nil
		}
	}
	return nil, ErrNotFound
}
