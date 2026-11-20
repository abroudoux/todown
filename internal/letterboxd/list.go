package letterboxd

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ListItem is one film of a Letterboxd list or watchlist.
type ListItem struct {
	Slug string // e.g. "the-matrix"
	Name string // e.g. "The Matrix (1999)", as shown on the list
}

// List is a Letterboxd list or watchlist with its films.
type List struct {
	URL   string
	Name  string // e.g. "terrence malick" or "Dave's Watchlist"
	Items []ListItem
}

// URL is the film page of the item.
func (i ListItem) URL() string { return "https://letterboxd.com/film/" + i.Slug + "/" }

var (
	listPathRe  = regexp.MustCompile(`^/([^/]+)/(list/[^/]+|watchlist)/?`)
	itemRe      = regexp.MustCompile(`<[^>]+data-target-link="/film/([^/"]+)/"[^>]*>`)
	itemNameRe  = regexp.MustCompile(`data-item-name="([^"]*)"`)
	nextPageRe  = regexp.MustCompile(`class="next" href="([^"]+)"`)
	listNameRe  = regexp.MustCompile(`<meta property="og:title" content="([^"]+)"`)
	maxListPage = 100
)

// NormalizeListURL checks that raw is a Letterboxd list or watchlist and
// returns its canonical first-page URL, e.g.
// https://letterboxd.com/dave/list/best-of-2026/ or https://letterboxd.com/dave/watchlist/.
func NormalizeListURL(raw string) (string, error) {
	if err := ValidateURL(raw); err != nil {
		return "", err
	}
	u, _ := url.Parse(raw)
	m := listPathRe.FindStringSubmatch(u.Path)
	if m == nil {
		return "", fmt.Errorf("ce n'est pas une liste ni une watchlist Letterboxd: %q (attendu: letterboxd.com/<membre>/list/<nom>/ ou letterboxd.com/<membre>/watchlist/)", raw)
	}
	return "https://letterboxd.com/" + m[1] + "/" + m[2] + "/", nil
}

// FetchList returns the name and every film of a public list or watchlist,
// following the pagination.
func FetchList(client *http.Client, rawURL string) (List, error) {
	next, err := NormalizeListURL(rawURL)
	if err != nil {
		return List{}, err
	}
	list := List{URL: next}
	var items []ListItem
	seen := map[string]bool{}
	for page := 0; next != "" && page < maxListPage; page++ {
		if page > 0 {
			time.Sleep(500 * time.Millisecond) // be gentle with Letterboxd
		}
		body, err := get(client, next)
		if err != nil {
			return List{}, err
		}
		if page == 0 {
			if m := listNameRe.FindStringSubmatch(body); m != nil {
				list.Name = strings.TrimSpace(html.UnescapeString(m[1]))
			}
		}
		for _, tag := range itemRe.FindAllStringSubmatch(body, -1) {
			slug := tag[1]
			if seen[slug] {
				continue
			}
			seen[slug] = true
			it := ListItem{Slug: slug, Name: slug}
			if n := itemNameRe.FindStringSubmatch(tag[0]); n != nil && n[1] != "" {
				it.Name = html.UnescapeString(n[1])
			}
			items = append(items, it)
		}
		next = ""
		if m := nextPageRe.FindStringSubmatch(body); m != nil {
			next = "https://letterboxd.com" + html.UnescapeString(m[1])
			if strings.HasPrefix(m[1], "http") {
				next = html.UnescapeString(m[1])
			}
		}
	}
	list.Items = items
	if list.Name == "" {
		list.Name = strings.Trim(strings.TrimPrefix(strings.TrimPrefix(list.URL, "https://letterboxd.com/"), "/"), "/")
	}
	return list, nil
}
