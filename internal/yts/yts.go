// Package yts is a minimal client for the YTS movies API.
package yts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const BaseURL = "https://movies-api.accel.li/api/v2/"

type Torrent struct {
	URL       string `json:"url"`
	Hash      string `json:"hash"`
	Quality   string `json:"quality"`
	Type      string `json:"type"`
	Codec     string `json:"video_codec"`
	Seeds     int    `json:"seeds"`
	Peers     int    `json:"peers"`
	Size      string `json:"size"`
	SizeBytes int64  `json:"size_bytes"`
}

type Movie struct {
	ID        int       `json:"id"`
	IMDbCode  string    `json:"imdb_code"`
	Title     string    `json:"title"`
	TitleLong string    `json:"title_long"`
	Year      int       `json:"year"`
	Cover     string    `json:"medium_cover_image"`
	Torrents  []Torrent `json:"torrents"`
}

type listResponse struct {
	Status        string `json:"status"`
	StatusMessage string `json:"status_message"`
	Data          struct {
		MovieCount int     `json:"movie_count"`
		Movies     []Movie `json:"movies"`
	} `json:"data"`
}

type Client struct {
	HTTP    *http.Client
	BaseURL string
}

func New(httpClient *http.Client) *Client {
	return &Client{HTTP: httpClient, BaseURL: BaseURL}
}

// Search calls list_movies.json with the given query term (title or IMDb ID).
func (c *Client) Search(query string) ([]Movie, error) {
	q := url.Values{}
	q.Set("query_term", query)
	q.Set("limit", "50")

	resp, err := c.HTTP.Get(c.BaseURL + "list_movies.json?" + q.Encode())
	if err != nil {
		return nil, fmt.Errorf("appel API YTS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API YTS a répondu %s", resp.Status)
	}

	var lr listResponse
	if err := json.NewDecoder(resp.Body).Decode(&lr); err != nil {
		return nil, fmt.Errorf("réponse YTS illisible: %w", err)
	}
	if lr.Status != "ok" {
		return nil, fmt.Errorf("API YTS: %s", lr.StatusMessage)
	}
	return lr.Data.Movies, nil
}

// Find looks a movie up, by IMDb ID when available, otherwise by title (+ year).
// ErrNotFound means YTS has no release of the film.
var ErrNotFound = errors.New("aucun film correspondant sur YTS")

func (c *Client) Find(title string, year int, imdbID string) (*Movie, error) {
	if imdbID != "" {
		movies, err := c.Search(imdbID)
		if err != nil {
			return nil, err
		}
		for i := range movies {
			if strings.EqualFold(movies[i].IMDbCode, imdbID) {
				return &movies[i], nil
			}
		}
	}

	movies, err := c.Search(title)
	if err != nil {
		return nil, err
	}
	for i := range movies {
		m := &movies[i]
		if strings.EqualFold(m.Title, title) && (year == 0 || m.Year == year) {
			return m, nil
		}
	}
	// Tolerate a one-year gap (release dates sometimes differ between sources).
	for i := range movies {
		m := &movies[i]
		if strings.EqualFold(m.Title, title) && year != 0 && abs(m.Year-year) <= 1 {
			return m, nil
		}
	}
	return nil, ErrNotFound
}

// qualityRank orders qualities from worst to best.
var qualityRank = map[string]int{"480p": 1, "720p": 2, "1080p": 3, "1080p.x265": 4, "2160p": 5, "3D": 0}

// Pick returns the torrent matching quality (most seeded first). If quality is
// empty or "best", it returns the highest quality available.
func Pick(torrents []Torrent, quality string) (*Torrent, error) {
	if len(torrents) == 0 {
		return nil, fmt.Errorf("aucun torrent disponible pour ce film")
	}

	var best *Torrent
	for i := range torrents {
		t := &torrents[i]
		if quality != "" && quality != "best" && !strings.EqualFold(t.Quality, quality) {
			continue
		}
		if best == nil || better(t, best) {
			best = t
		}
	}
	if best == nil {
		avail := make([]string, 0, len(torrents))
		for _, t := range torrents {
			avail = append(avail, t.Quality)
		}
		return nil, fmt.Errorf("qualité %q indisponible (dispo: %s)", quality, strings.Join(avail, ", "))
	}
	return best, nil
}

func better(a, b *Torrent) bool {
	if ra, rb := qualityRank[a.Quality], qualityRank[b.Quality]; ra != rb {
		return ra > rb
	}
	return a.Seeds > b.Seeds
}

// FetchTorrent downloads the .torrent file of t in memory. It fails when the
// YTS domain is blocked (French ISPs resolve it to localhost); the magnet
// link then does the job.
func (c *Client) FetchTorrent(t *Torrent) ([]byte, error) {
	resp, err := c.HTTP.Get(t.URL)
	if err != nil {
		return nil, fmt.Errorf("téléchargement du .torrent: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("téléchargement du .torrent: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || data[0] != 'd' { // a .torrent is a bencoded dictionary
		return nil, fmt.Errorf("téléchargement du .torrent: réponse qui n'est pas un .torrent")
	}
	return data, nil
}

// Download fetches the .torrent file for t into dir and returns its path.
func (c *Client) Download(m *Movie, t *Torrent, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := c.FetchTorrent(t)
	if err != nil {
		return "", err
	}

	name := sanitize(fmt.Sprintf("%s [%s] [%s].torrent", m.TitleLong, t.Quality, t.Type))
	path := filepath.Join(dir, name)

	tmp, err := os.CreateTemp(dir, ".todown-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// Trackers recommended by the YTS API documentation.
var Trackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://tracker.torrent.eu.org:451/announce",
	"udp://tracker.dler.org:6969/announce",
	"udp://open.stealth.si:80/announce",
	"udp://open.demonii.com:1337/announce",
	"https://tracker.moeblog.cn:443/announce",
	"udp://open.dstud.io:6969/announce",
	"udp://tracker.srv00.com:6969/announce",
	"https://tracker.zhuqiy.com:443/announce",
	"https://tracker.pmman.tech:443/announce",
}

// Magnet builds the magnet link for t, as described in the YTS API docs.
func Magnet(m *Movie, t *Torrent) string {
	var b strings.Builder
	b.WriteString("magnet:?xt=urn:btih:" + t.Hash)
	b.WriteString("&dn=" + url.QueryEscape(fmt.Sprintf("%s [%s] [YTS]", m.TitleLong, t.Quality)))
	for _, tr := range Trackers {
		b.WriteString("&tr=" + url.QueryEscape(tr))
	}
	return b.String()
}

func sanitize(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '-'
		}
		return r
	}, name)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
