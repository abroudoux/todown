// Package letterboxd extracts film metadata from a Letterboxd film page.
package letterboxd

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Film holds the information needed to look a film up elsewhere.
type Film struct {
	Title  string
	Year   int
	IMDbID string // e.g. "tt0133093", empty if not found on the page
	Poster string // poster image URL (Letterboxd CDN), empty if not found

	Runtime       int    // minutes, 0 if unknown
	OriginalTitle string // title in the original language, empty if the page has none
}

func (f Film) String() string {
	if f.Year > 0 {
		return fmt.Sprintf("%s (%d)", f.Title, f.Year)
	}
	return f.Title
}

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36"

var (
	ogTitleRe   = regexp.MustCompile(`<meta[^>]+property="og:title"[^>]+content="([^"]+)"`)
	imdbRe      = regexp.MustCompile(`imdb\.com/title/(tt\d+)`)
	posterRe    = regexp.MustCompile(`"image":"(https://a\.ltrbxd\.com/resized/film-poster/[^"]+)"`)
	runtimeRe   = regexp.MustCompile(`text-footer">\s*(\d+)&nbsp;mins`)
	originalRe  = regexp.MustCompile(`class="originalname[^"]*"[^>]*>(?:\s*<[^>]+>)*\s*([^<]+)`)
	titleYearRe = regexp.MustCompile(`^(.*?)\s*\((\d{4})\)$`)
)

// ValidateURL checks that raw looks like a Letterboxd link (letterboxd.com or boxd.it).
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("lien invalide: %q", raw)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	if host != "letterboxd.com" && host != "boxd.it" {
		return fmt.Errorf("ce n'est pas un lien Letterboxd: %q", raw)
	}
	return nil
}

// Fetch downloads the Letterboxd page at rawURL and extracts the film info.
func Fetch(client *http.Client, rawURL string) (Film, error) {
	page, err := get(client, rawURL)
	if err != nil {
		return Film{}, err
	}
	return Parse(page)
}

// get downloads a Letterboxd page with a browser User-Agent.
func get(client *http.Client, rawURL string) (string, error) {
	if err := ValidateURL(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("récupération de la page Letterboxd: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Letterboxd a répondu %s pour %s", resp.Status, rawURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// Parse extracts the film info from the HTML of a Letterboxd film page.
func Parse(page string) (Film, error) {
	m := ogTitleRe.FindStringSubmatch(page)
	if m == nil {
		return Film{}, fmt.Errorf("titre introuvable dans la page (est-ce bien une page de film ?)")
	}
	raw := strings.TrimSpace(html.UnescapeString(m[1]))

	film := Film{Title: raw}
	if ty := titleYearRe.FindStringSubmatch(raw); ty != nil {
		film.Title = ty[1]
		film.Year, _ = strconv.Atoi(ty[2])
	}
	if im := imdbRe.FindStringSubmatch(page); im != nil {
		film.IMDbID = im[1]
	}
	if po := posterRe.FindStringSubmatch(page); po != nil {
		film.Poster = po[1]
	}
	if rt := runtimeRe.FindStringSubmatch(page); rt != nil {
		film.Runtime, _ = strconv.Atoi(rt[1])
	}
	if orig := originalRe.FindStringSubmatch(page); orig != nil {
		film.OriginalTitle = strings.TrimSpace(html.UnescapeString(orig[1]))
	}
	return film, nil
}
