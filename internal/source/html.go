package source

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

const maxDocumentBytes int64 = 64 << 20

var (
	cssURL = regexp.MustCompile(`(?i)url\(\s*['"]?([^'"\)]+)['"]?\s*\)`)

	episodeTable       = cascadia.MustCompile(".episode-table")
	firstTable         = goquery.SingleMatcher(episodeTable)
	catalogSectionsSel = cascadia.MustCompile(".sk-bangumi[data-dayofweek]")
	anULItemsSel       = cascadia.MustCompile(".an-ul > li")
	posterAttrSel      = goquery.Single("[data-bangumiid][data-src]")
	anTextSel          = goquery.Single(".an-text")
	anInfoTitleSel     = goquery.Single(".an-info-group [title]")
	anTextLinkSel      = cascadia.MustCompile("a.an-text")
	searchLinkSel      = goquery.Single("a[href]")
	searchTitleSel     = goquery.Single(".an-info-group [title], [title]")
	dataSrcSel         = goquery.Single("[data-src]")
	centralContainer   = goquery.Single(".central-container")
	leftbarNav         = goquery.Single(".leftbar-nav")
	subgroupNameSel    = cascadia.MustCompile(".subgroup-name")
	subgroupTextSel    = cascadia.MustCompile(".subgroup-text")
	publishGroupLink   = goquery.Single("a[href^='/Home/PublishGroup/']")
	expandEpisodeSel   = cascadia.MustCompile(".js-expand-episode")
	bangumiInfoSel     = cascadia.MustCompile(".bangumi-info")

	seasonMap = map[string]string{
		"冬": "冬", "春": "春", "夏": "夏", "秋": "秋",
		"winter": "冬", "spring": "春", "summer": "夏", "autumn": "秋", "fall": "秋",
	}
	weekdayMap = map[string]string{
		"星期日": "0", "星期天": "0", "星期一": "1", "星期二": "2",
		"星期三": "3", "星期四": "4", "星期五": "5", "星期六": "6",
	}
)

func isNumericID(s string) bool {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isHashID(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < 40; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func asciiLowerIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func (c *Client) document(ctx context.Context, path string, query url.Values) (*goquery.Document, *url.URL, error) {
	endpoint, err := c.endpoint(path, query)
	if err != nil {
		return nil, nil, err
	}
	body, base, err := c.get(ctx, endpoint, maxDocumentBytes)
	if err != nil {
		return nil, nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrStructure, err)
	}
	// HTML parsing repairs truncated tables, which could otherwise look like a
	// legitimate short final history response.
	if doc.FindMatcher(firstTable).Length() > 0 && !hasClosingTableTag(body) {
		return nil, nil, fmt.Errorf("%w: unterminated episode table", ErrStructure)
	}
	return doc, base, nil
}

func hasClosingTableTag(body []byte) bool {
	const tagLen = len("</table>")
	for i := len(body) - tagLen; i >= 0; i-- {
		if body[i] == '<' &&
			body[i+1] == '/' &&
			(body[i+2]|0x20) == 't' &&
			(body[i+3]|0x20) == 'a' &&
			(body[i+4]|0x20) == 'b' &&
			(body[i+5]|0x20) == 'l' &&
			(body[i+6]|0x20) == 'e' &&
			body[i+7] == '>' {
			return true
		}
	}
	return false
}

func clean(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if s[0] != ' ' && s[n-1] != ' ' {
		alreadyClean := true
		prevSpace := false
		for i := 0; i < n; i++ {
			c := s[i]
			if c == ' ' {
				if prevSpace {
					alreadyClean = false
					break
				}
				prevSpace = true
				continue
			}
			prevSpace = false
			if c < ' ' || c == 0x7f {
				alreadyClean = false
				break
			}
			// Non-ASCII whitespace (U+0085, U+00A0, U+1680, U+2000-U+205F, U+3000)
			// always starts with 0xC2, 0xE1, 0xE2, or 0xE3 0x80 0x80.
			if c >= 0x80 {
				if c == 0xc2 || c == 0xe1 || c == 0xe2 || (c == 0xe3 && i+2 < n && s[i+1] == 0x80 && s[i+2] == 0x80) {
					alreadyClean = false
					break
				}
			}
		}
		if alreadyClean {
			return s
		}
	}
	return strings.Join(strings.Fields(s), " ")
}

func absoluteURL(base *url.URL, raw string) (string, error) {
	resolved, _, err := resolveHTTPURLPath(base, raw)
	return resolved, err
}

func isCleanRootRelativePath(raw string) bool {
	if len(raw) < 2 || raw[0] != '/' || raw[1] == '/' {
		return false
	}
	for i := 1; i < len(raw); i++ {
		c := raw[i]
		if c <= ' ' || c == 0x7f || c == '?' || c == '#' || c == '%' || c == '\\' {
			return false
		}
		if c == '.' && raw[i-1] == '/' && (i+1 == len(raw) || raw[i+1] == '/' || (raw[i+1] == '.' && (i+2 == len(raw) || raw[i+2] == '/'))) {
			return false
		}
	}
	return true
}

func resolveHTTPURLPath(base *url.URL, raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("%w: missing or invalid URL", ErrStructure)
	}
	if base != nil && (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" && base.User == nil && isCleanRootRelativePath(trimmed) {
		return base.Scheme + "://" + base.Host + trimmed, trimmed, nil
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("%w: missing or invalid URL", ErrStructure)
	}
	u := base.ResolveReference(ref)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", "", fmt.Errorf("%w: mikan: expected an absolute HTTP(S) URL", ErrStructure)
	}
	return u.String(), u.Path, nil
}

func idFromURL(raw, prefix string) (string, error) {
	// Fast path for plain root-relative paths like /Home/Episode/<hash>.
	if len(raw) >= len(prefix) && raw[0] == '/' && strings.EqualFold(raw[:len(prefix)], prefix) {
		rest := raw[len(prefix):]
		cleanPath := true
		for i := 0; i < len(rest); i++ {
			c := rest[i]
			if c <= ' ' || c == 0x7f || c == '?' || c == '#' || c == '%' {
				cleanPath = false
				break
			}
		}
		if cleanPath {
			return strings.TrimSuffix(rest, "/"), nil
		}
	}
	u, err := url.Parse(raw)
	if err != nil || len(u.Path) < len(prefix) || !strings.EqualFold(u.Path[:len(prefix)], prefix) {
		return "", fmt.Errorf("%w: invalid %s link", ErrStructure, prefix)
	}
	return strings.TrimSuffix(u.Path[len(prefix):], "/"), nil
}

// Catalog takes a season as the source site writes it (the four Chinese season
// characters) or as its English name. The Chinese characters are the site's
// own vocabulary and stay untranslated.
func (c *Client) Catalog(ctx context.Context, year int, season string) ([]Anime, error) {
	s, ok := seasonMap[strings.ToLower(strings.TrimSpace(season))]
	if !ok || year < 1900 || year > 9999 {
		return nil, fmt.Errorf("mikan: invalid catalog year or season")
	}
	doc, base, err := c.document(ctx, "/Home/BangumiCoverFlowByDayOfWeek", url.Values{"year": {strconv.Itoa(year)}, "seasonStr": {s}})
	if err != nil {
		return nil, err
	}
	sections := doc.FindMatcher(catalogSectionsSel)
	if sections.Length() == 0 {
		return nil, fmt.Errorf("%w: missing catalog sections", ErrStructure)
	}
	items := make([]Anime, 0, 64)
	seen := make(map[string]bool, 64)
	var parseErr error
	sections.EachWithBreak(func(_ int, section *goquery.Selection) bool {
		day := section.AttrOr("data-dayofweek", "")
		if len(day) != 1 || day[0] < '0' || day[0] > '8' {
			parseErr = fmt.Errorf("%w: invalid catalog day", ErrStructure)
			return false
		}
		if day == "7" || day == "8" {
			day = ""
		}
		section.FindMatcher(anULItemsSel).EachWithBreak(func(_ int, li *goquery.Selection) bool {
			poster := li.FindMatcher(posterAttrSel)
			id := poster.AttrOr("data-bangumiid", "")
			title := clean(li.FindMatcher(anTextSel).Text())
			if title == "" {
				title = clean(li.FindMatcher(anInfoTitleSel).AttrOr("title", ""))
			}
			cover, coverErr := absoluteURL(base, poster.AttrOr("data-src", ""))
			if !isNumericID(id) || title == "" || coverErr != nil {
				parseErr = fmt.Errorf("%w: malformed catalog entry %q", ErrStructure, id)
				return false
			}
			if link := li.FindMatcher(anTextLinkSel); link.Length() > 0 {
				linkedID, err := idFromURL(link.AttrOr("href", ""), "/Home/Bangumi/")
				if err != nil || linkedID != id {
					parseErr = fmt.Errorf("%w: catalog ID mismatch", ErrStructure)
					return false
				}
			}
			if seen[id] {
				return true
			}
			seen[id] = true
			items = append(items, Anime{ID: id, Title: title, Cover: cover, Day: day})
			return true
		})
		return parseErr == nil
	})
	if parseErr != nil {
		return nil, parseErr
	}
	// An empty section is valid; a populated card container with no recognized
	// cards indicates changed markup rather than an empty seasonal catalog.
	if len(items) == 0 && doc.Find(".an-box li, [data-bangumiid]").Length() > 0 {
		return nil, fmt.Errorf("%w: unrecognized catalog cards", ErrStructure)
	}
	return items, nil
}

// Search queries Mikan's global search page (/Home/Search) and returns the
// matching anime posters across all seasons. Results do not include a broadcast
// weekday; callers load Detail for full metadata and subtitle groups.
func (c *Client) Search(ctx context.Context, query string) ([]Anime, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, fmt.Errorf("mikan: empty search query")
	}
	doc, base, err := c.document(ctx, "/Home/Search", url.Values{"searchstr": {trimmed}})
	if err != nil {
		return nil, err
	}
	container := doc.FindMatcher(centralContainer)
	if container.Length() == 0 {
		if doc.Find(".no-subscribe-bangumi").Length() > 0 {
			return []Anime{}, nil
		}
		return nil, fmt.Errorf("%w: missing search result container", ErrStructure)
	}
	items := make([]Anime, 0)
	seen := make(map[string]bool)
	var parseErr error
	container.FindMatcher(anULItemsSel).EachWithBreak(func(_ int, li *goquery.Selection) bool {
		link := li.FindMatcher(searchLinkSel)
		id, idErr := idFromURL(link.AttrOr("href", ""), "/Home/Bangumi/")
		title := clean(li.FindMatcher(anTextSel).Text())
		if title == "" {
			title = clean(li.FindMatcher(searchTitleSel).AttrOr("title", ""))
		}
		cover, coverErr := absoluteURL(base, li.FindMatcher(dataSrcSel).AttrOr("data-src", ""))
		if idErr != nil || !isNumericID(id) || title == "" || coverErr != nil {
			parseErr = fmt.Errorf("%w: malformed search entry %q", ErrStructure, id)
			return false
		}
		if seen[id] {
			return true
		}
		seen[id] = true
		items = append(items, Anime{ID: id, Title: title, Cover: cover})
		return true
	})
	if parseErr != nil {
		return nil, parseErr
	}
	if len(items) == 0 && container.Find(".an-ul a[href], .an-ul li").Length() > 0 {
		return nil, fmt.Errorf("%w: unrecognized search cards", ErrStructure)
	}
	if len(items) == 0 && container.Find(".an-ul").Length() == 0 && container.FindMatcher(firstTable).Length() == 0 {
		return nil, fmt.Errorf("%w: missing search results content", ErrStructure)
	}
	return items, nil
}

func (c *Client) Detail(ctx context.Context, animeID string) (Detail, error) {
	if !isNumericID(animeID) {
		return Detail{}, fmt.Errorf("mikan: invalid anime ID")
	}
	doc, base, err := c.document(ctx, "/Home/Bangumi/"+animeID, nil)
	if err != nil {
		return Detail{}, err
	}
	title := doc.Find(".bangumi-title").First()
	titleText := clean(title.Text())
	rssURL, err := url.Parse(title.Find("a.mikan-rss").AttrOr("href", ""))
	if err != nil || rssURL.Query().Get("bangumiId") != animeID || titleText == "" {
		return Detail{}, fmt.Errorf("%w: missing or mismatched anime identity", ErrStructure)
	}
	style := doc.Find(".bangumi-poster").First().AttrOr("style", "")
	match := cssURL.FindStringSubmatch(style)
	if len(match) != 2 {
		return Detail{}, fmt.Errorf("%w: missing anime cover", ErrStructure)
	}
	cover, err := absoluteURL(base, match[1])
	if err != nil {
		return Detail{}, err
	}
	leftbar := doc.FindMatcher(leftbarNav)
	central := doc.FindMatcher(centralContainer)
	result := Detail{Anime: Anime{ID: animeID, Title: titleText, Cover: cover,
		Summary: clean(doc.Find(".central-container > .header2-desc, .bangumi-summary, .bangumi-description").First().Text())}, Groups: make([]Group, 0)}
	doc.FindMatcher(bangumiInfoSel).Each(func(_ int, info *goquery.Selection) {
		text := clean(info.Text())
		switch {
		case strings.HasPrefix(text, "放送日期："):
			result.Anime.Day = weekday(strings.TrimSpace(strings.TrimPrefix(text, "放送日期：")))
		case strings.HasPrefix(text, "放送开始："):
			result.Anime.BroadcastStart = strings.TrimSpace(strings.TrimPrefix(text, "放送开始："))
		case strings.HasPrefix(text, "官方网站："):
			if u, err := httpURL(info.FindMatcher(searchLinkSel).AttrOr("href", "")); err == nil {
				result.Anime.OfficialURL = u.String()
			}
		case strings.HasPrefix(text, "Bangumi番组计划链接："):
			if u, err := httpURL(info.FindMatcher(searchLinkSel).AttrOr("href", "")); err == nil {
				result.Anime.BangumiURL = u.String()
			}
		}
	})
	seen := make(map[string]bool)
	subgroupNodes := leftbar.FindMatcher(subgroupNameSel)
	groupNames := make(map[string]string, subgroupNodes.Length())
	subgroupAnchors := make([]string, 0, subgroupNodes.Length())
	subgroupNodes.Each(func(_ int, group *goquery.Selection) {
		anchor := strings.TrimPrefix(group.AttrOr("data-anchor", ""), "#")
		groupNames[anchor] = clean(group.Text())
		subgroupAnchors = append(subgroupAnchors, anchor)
	})
	var parseErr error
	central.FindMatcher(subgroupTextSel).EachWithBreak(func(_ int, header *goquery.Selection) bool {
		id := header.AttrOr("id", "")
		name := groupNames[id]
		if name == "" {
			name = clean(header.ChildrenMatcher(publishGroupLink).Text())
		}
		if !isNumericID(id) || name == "" || seen[id] {
			parseErr = fmt.Errorf("%w: malformed or duplicate subtitle group %q (%q)", ErrStructure, id, name)
			return false
		}
		table := header.Next()
		resources, err := parseTable(table, base)
		if err != nil {
			parseErr = err
			return false
		}
		count := len(resources)
		expand := table.NextMatcher(expandEpisodeSel)
		if expand.Length() > 0 {
			if expand.AttrOr("data-bangumiid", "") != animeID || expand.AttrOr("data-subtitlegroupid", "") != id {
				parseErr = fmt.Errorf("%w: expansion group mismatch", ErrStructure)
				return false
			}
			count = -1
		}
		seen[id] = true
		result.Groups = append(result.Groups, Group{ID: id, Name: name, Count: count, Preview: resources})
		return true
	})
	if parseErr != nil {
		return Detail{}, parseErr
	}
	if leftbar.Length() == 0 || central.Length() == 0 {
		return Detail{}, fmt.Errorf("%w: missing subtitle group containers", ErrStructure)
	}
	for _, anchor := range subgroupAnchors {
		if !seen[anchor] {
			return Detail{}, fmt.Errorf("%w: missing subtitle group table", ErrStructure)
		}
	}
	return result, nil
}

func weekday(text string) string { return weekdayMap[text] }

// History retrieves successively larger whole tables. A partial result is never
// returned on failure or if the bounded take limit is reached without exhaustion.
func (c *Client) History(ctx context.Context, animeID, groupID string) ([]Resource, error) {
	if !isNumericID(animeID) || !isNumericID(groupID) {
		return nil, fmt.Errorf("mikan: invalid anime or subtitle group ID")
	}
	var previous []Resource
	for take := c.initialTake; take <= c.maxTake; take *= 2 {
		doc, base, err := c.document(ctx, "/Home/ExpandEpisodeTable", url.Values{
			"bangumiId": {animeID}, "subtitleGroupId": {groupID}, "take": {strconv.Itoa(take)},
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
		}
		items, err := parseTable(doc.FindMatcher(episodeTable), base)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
		}
		if len(items) > take || !containsHistory(items, previous) {
			return nil, fmt.Errorf("%w: history regressed or exceeded requested take", ErrIncompleteHistory)
		}
		if len(items) == 0 {
			// The endpoint returns the same empty table for an unknown group as
			// for a valid empty group; check the detail page before accepting it.
			detail, err := c.Detail(ctx, animeID)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
			}
			for _, group := range detail.Groups {
				if group.ID == groupID && group.Count == 0 {
					return items, nil
				}
				if group.ID == groupID {
					return nil, fmt.Errorf("%w: empty response for a nonempty group", ErrIncompleteHistory)
				}
			}
			return nil, ErrNotFound
		}
		if len(items) < take {
			return items, nil
		}
		previous = items
	}
	return nil, fmt.Errorf("%w: take limit %d reached", ErrIncompleteHistory, c.maxTake)
}

func containsHistory(items, previous []Resource) bool {
	if len(previous) == 0 {
		return true
	}
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		ids[item.ID] = true
	}
	for _, item := range previous {
		if !ids[item.ID] {
			return false
		}
	}
	return true
}

func nodeAttr(n *html.Node, key string) (string, bool) {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val, true
		}
	}
	return "", false
}

func nodeHasClass(n *html.Node, class string) bool {
	val, ok := nodeAttr(n, "class")
	if !ok {
		return false
	}
	for len(val) >= len(class) {
		i := 0
		for i < len(val) && (val[i] == ' ' || val[i] == '\t' || val[i] == '\n' || val[i] == '\r' || val[i] == '\f') {
			i++
		}
		val = val[i:]
		if len(val) < len(class) {
			return false
		}
		j := 0
		for j < len(val) && val[j] != ' ' && val[j] != '\t' && val[j] != '\n' && val[j] != '\r' && val[j] != '\f' {
			j++
		}
		if val[:j] == class {
			return true
		}
		val = val[j:]
	}
	return false
}

func nodeText(n *html.Node) string {
	if n == nil {
		return ""
	}
	if child := n.FirstChild; child != nil && child == n.LastChild && child.Type == html.TextNode {
		return child.Data
	}
	var b strings.Builder
	var collect func(*html.Node)
	collect = func(cur *html.Node) {
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				b.WriteString(c.Data)
			} else if c.FirstChild != nil {
				collect(c)
			}
		}
	}
	collect(n)
	return b.String()
}

func nextElementSibling(n *html.Node) *html.Node {
	for cur := n.NextSibling; cur != nil; cur = cur.NextSibling {
		if cur.Type == html.ElementNode {
			return cur
		}
	}
	return nil
}

func findSingleEpisodeTableBody(root *html.Node) (*html.Node, bool) {
	if root == nil || root.Type != html.ElementNode || !nodeHasClass(root, "episode-table") {
		return nil, false
	}
	var tableNode *html.Node
	tableCount := 0
	var walkTables func(*html.Node)
	walkTables = func(cur *html.Node) {
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			if c.Data == "table" {
				tableCount++
				tableNode = c
				if tableCount > 1 {
					return
				}
			}
			walkTables(c)
			if tableCount > 1 {
				return
			}
		}
	}
	walkTables(root)
	if tableCount != 1 {
		return nil, false
	}
	var bodyNode *html.Node
	bodyCount := 0
	for c := tableNode.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "tbody" {
			bodyCount++
			bodyNode = c
		}
	}
	if bodyCount != 1 {
		return nil, false
	}
	return bodyNode, true
}

func parseTable(container *goquery.Selection, base *url.URL) ([]Resource, error) {
	if container == nil || len(container.Nodes) != 1 {
		return nil, fmt.Errorf("%w: missing episode table", ErrStructure)
	}
	tbody, ok := findSingleEpisodeTableBody(container.Nodes[0])
	if !ok {
		return nil, fmt.Errorf("%w: missing episode table", ErrStructure)
	}
	rowCount := 0
	for c := tbody.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "tr" {
			rowCount++
		}
	}
	items := make([]Resource, 0, rowCount)
	seen := make(map[string]bool, rowCount)
	for row := tbody.FirstChild; row != nil; row = row.NextSibling {
		if row.Type != html.ElementNode || row.Data != "tr" {
			continue
		}
		var (
			linkNode    *html.Node
			linkCell    *html.Node
			linkCount   int
			magnetCopyV string
			magnetDataV string
			torrentHref string
		)
		var walkRow func(n *html.Node, curTD *html.Node)
		walkRow = func(n *html.Node, curTD *html.Node) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type != html.ElementNode {
					continue
				}
				td := curTD
				if c.Data == "td" {
					td = c
				}
				if c.Data == "a" {
					if nodeHasClass(c, "magnet-link-wrap") {
						linkCount++
						if linkCount == 1 {
							linkNode = c
							linkCell = td
						}
					}
					if torrentHref == "" {
						if href, ok := nodeAttr(c, "href"); ok && strings.Contains(href, "/Download/") {
							torrentHref = href
						}
					}
				}
				if magnetCopyV == "" {
					if v, ok := nodeAttr(c, "data-clipboard-text"); ok && strings.HasPrefix(v, "magnet:") {
						magnetCopyV = v
					}
				}
				if magnetDataV == "" {
					if v, ok := nodeAttr(c, "data-magnet"); ok {
						magnetDataV = v
					}
				}
				if c.FirstChild != nil {
					walkRow(c, td)
				}
			}
		}
		walkRow(row, nil)

		var linkHref string
		if linkNode != nil {
			linkHref, _ = nodeAttr(linkNode, "href")
		}
		id, err := idFromURL(linkHref, "/Home/Episode/")
		id = asciiLowerIfNeeded(id)
		title := strings.TrimSpace(nodeText(linkNode))
		if err != nil || linkCount != 1 || !isHashID(id) || title == "" || seen[id] {
			return nil, fmt.Errorf("%w: malformed or duplicate episode %q", ErrStructure, id)
		}
		magnet := magnetCopyV
		if magnet == "" {
			magnet = magnetDataV
		}
		if !episodeMagnetMatches(magnet, id) {
			return nil, fmt.Errorf("%w: missing or mismatched episode magnet", ErrStructure)
		}
		var sizeCell, pubCell *html.Node
		if linkCell != nil {
			sizeCell = nextElementSibling(linkCell)
			if sizeCell != nil {
				pubCell = nextElementSibling(sizeCell)
			}
		}
		sizeLabel := clean(nodeText(sizeCell))
		size, sizeErr := parseSize(sizeLabel)
		published := clean(nodeText(pubCell))
		torrent, torrentErr := episodeTorrentURL(base, torrentHref, id)
		if sizeErr != nil || published == "" || torrentErr != nil {
			return nil, fmt.Errorf("%w: episode %s has invalid size %q, date %q or torrent %q", ErrStructure, id, sizeLabel, published, torrent)
		}
		seen[id] = true
		items = append(items, Resource{ID: id, Title: title, Published: published, Size: size, Magnet: magnet, TorrentURL: torrent})
	}
	return items, nil
}

func episodeMagnetMatches(raw, id string) bool {
	if len(raw) >= len("magnet:?xt=urn:btih:")+len(id) &&
		strings.HasPrefix(raw, "magnet:?xt=urn:btih:") {
		rest := raw[len("magnet:?xt=urn:btih:"):]
		if strings.EqualFold(rest[:len(id)], id) {
			after := len(id)
			if after == len(rest) || rest[after] == '&' || rest[after] == '#' {
				valid := true
				for i := 0; i < len(raw); i++ {
					if raw[i] < 0x20 || raw[i] == 0x7f {
						valid = false
						break
					}
				}
				if valid {
					return true
				}
			}
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "magnet" {
		return false
	}
	if rest, ok := strings.CutPrefix(u.RawQuery, "xt=urn:btih:"); ok {
		hash := rest
		if amp := strings.IndexByte(rest, '&'); amp >= 0 {
			hash = rest[:amp]
		}
		if strings.EqualFold(hash, id) {
			return true
		}
	}
	return strings.EqualFold(u.Query().Get("xt"), "urn:btih:"+id)
}

func episodeTorrentURL(base *url.URL, raw, id string) (string, error) {
	resolved, path, err := resolveHTTPURLPath(base, raw)
	if err != nil {
		return "", err
	}
	const ext = ".torrent"
	need := 1 + len(id) + len(ext)
	if len(path) < need ||
		path[len(path)-need] != '/' ||
		!strings.EqualFold(path[len(path)-need+1:len(path)-len(ext)], id) ||
		!strings.EqualFold(path[len(path)-len(ext):], ext) {
		return resolved, fmt.Errorf("%w: mismatched torrent path", ErrStructure)
	}
	return resolved, nil
}

func parseSize(text string) (int64, error) {
	// Some older entries have an empty size cell; zero means not supplied.
	if text == "" {
		return 0, nil
	}
	n := len(text)
	i := 0
	// Parse integer part with optional valid 3-digit comma grouping.
	digitsStart := i
	for i < n && text[i] >= '0' && text[i] <= '9' {
		i++
	}
	firstGroupLen := i - digitsStart
	if firstGroupLen == 0 {
		return 0, fmt.Errorf("invalid source size %q", text)
	}
	hasComma := false
	if i < n && text[i] == ',' {
		if firstGroupLen > 3 {
			return 0, fmt.Errorf("invalid source size %q", text)
		}
		hasComma = true
		for i < n && text[i] == ',' {
			i++
			gStart := i
			for i < n && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			if i-gStart != 3 {
				return 0, fmt.Errorf("invalid source size %q", text)
			}
		}
	}
	// Optional fractional part.
	if i < n && text[i] == '.' {
		i++
		fStart := i
		for i < n && text[i] >= '0' && text[i] <= '9' {
			i++
		}
		if i == fStart {
			return 0, fmt.Errorf("invalid source size %q", text)
		}
	}
	numEnd := i
	// Skip optional whitespace before unit.
	for i < n && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r' || text[i] == '\f') {
		i++
	}
	unit := text[i:]
	var mult float64
	switch len(unit) {
	case 1:
		if unit[0] == 'B' || unit[0] == 'b' {
			mult = 1
		}
	case 2:
		if unit[1] == 'B' || unit[1] == 'b' {
			switch unit[0] | 0x20 {
			case 'k':
				mult = 1024
			case 'm':
				mult = 1024 * 1024
			case 'g':
				mult = 1024 * 1024 * 1024
			case 't':
				mult = 1024 * 1024 * 1024 * 1024
			}
		}
	case 3:
		if (unit[1] == 'I' || unit[1] == 'i') && (unit[2] == 'B' || unit[2] == 'b') {
			switch unit[0] | 0x20 {
			case 'k':
				mult = 1024
			case 'm':
				mult = 1024 * 1024
			case 'g':
				mult = 1024 * 1024 * 1024
			case 't':
				mult = 1024 * 1024 * 1024 * 1024
			}
		}
	}
	if mult == 0 {
		return 0, fmt.Errorf("invalid source size %q", text)
	}
	numStr := text[:numEnd]
	if hasComma {
		var buf [64]byte
		if len(numStr) <= len(buf) {
			out := buf[:0]
			for j := 0; j < len(numStr); j++ {
				if numStr[j] != ',' {
					out = append(out, numStr[j])
				}
			}
			numStr = string(out)
		} else {
			numStr = strings.ReplaceAll(numStr, ",", "")
		}
	}
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, err
	}
	v *= mult
	if math.IsInf(v, 0) || v >= math.MaxInt64 {
		return 0, fmt.Errorf("source size overflow")
	}
	return int64(math.Round(v)), nil
}
