// Package opensubtitles is a minimal client for the OpenSubtitles.com REST API (v1).
//
// Configuration (environment variables):
//
//	OPENSUBTITLES_API_KEY   required, from https://www.opensubtitles.com/consumers
//	OPENSUBTITLES_USERNAME  optional but recommended (higher download quota)
//	OPENSUBTITLES_PASSWORD  optional, with the username
package opensubtitles

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/secrets"
)

const (
	defaultBase = "https://api.opensubtitles.com/api/v1"
	userAgent   = "todown v0.1"
)

// BaseURL is the API root (a variable for tests).
var BaseURL = defaultBase

// ErrBadLogin means OpenSubtitles rejected the username or password.
var ErrBadLogin = errors.New("identifiant (pas l'email) ou mot de passe incorrect")

// ErrNoAPIKey is returned when OPENSUBTITLES_API_KEY is not set.
var ErrNoAPIKey = errors.New("OPENSUBTITLES_API_KEY non défini")

type Client struct {
	HTTP     *http.Client
	APIKey   string
	Username string
	Password string

	// LoginErr is set when the username/password were rejected; downloads
	// then continue anonymously with the API key.
	LoginErr error

	base  string
	token string
}

// AppAPIKey is the application's own API key, injected at build time with
// -ldflags "-X github.com/abroudoux/todown/internal/opensubtitles.AppAPIKey=...".
// It is empty in the repository.
var AppAPIKey string

// HasAPIKey reports whether an API key is available (environment, the
// user's stored key or the app's own), without reading the stored account.
// The stored key is cached by secrets.HasAPIKey (no keyring read per call).
func HasAPIKey() bool {
	return os.Getenv("OPENSUBTITLES_API_KEY") != "" || AppAPIKey != "" || secrets.HasAPIKey()
}

// apiKey is the API key to use: OPENSUBTITLES_API_KEY, else the personal key
// stored with the secrets (migrated from an older todown), else AppAPIKey.
func apiKey() string {
	if k := os.Getenv("OPENSUBTITLES_API_KEY"); k != "" {
		return k
	}
	if k := secrets.APIKey(); k != "" {
		return k
	}
	return AppAPIKey
}

// New builds a client. Each setting comes from the environment first (CLI,
// backward compatible), then from the secrets store, then from AppAPIKey
// (API key only).
func New(httpClient *http.Client) (*Client, error) {
	c := &Client{
		HTTP:     httpClient,
		APIKey:   apiKey(),
		Username: os.Getenv("OPENSUBTITLES_USERNAME"),
		Password: os.Getenv("OPENSUBTITLES_PASSWORD"),
		base:     BaseURL,
	}
	if c.Username == "" && c.Password == "" {
		if u, p, err := secrets.OpenSubtitles(); err == nil {
			c.Username, c.Password = u, p
		}
	}
	if c.APIKey == "" {
		return nil, ErrNoAPIKey
	}
	return c, nil
}

// ConsumersURL is where a user creates their own API key.
const ConsumersURL = "https://www.opensubtitles.com/fr/consumers"

// HasAppKey reports whether this build carries the app's own API key; when
// it does not, each user enters their own.
func HasAppKey() bool { return AppAPIKey != "" }

// CheckLogin logs in with user and pass to check them (ErrBadLogin when
// rejected), using the API key of New.
func CheckLogin(httpClient *http.Client, user, pass string) error {
	return CheckLoginWithKey(httpClient, apiKey(), user, pass)
}

// CheckLoginWithKey is CheckLogin with the given API key (one the user is
// entering, not stored yet).
func CheckLoginWithKey(httpClient *http.Client, key, user, pass string) error {
	if key == "" {
		return ErrNoAPIKey
	}
	c := &Client{HTTP: httpClient, APIKey: key, Username: user, Password: pass, base: BaseURL}
	if err := c.login(); err != nil {
		if errors.Is(err, ErrBadLogin) {
			return ErrBadLogin
		}
		return err
	}
	return nil
}

// FromEnv builds a client from the OPENSUBTITLES_* environment variables.
func FromEnv(httpClient *http.Client) (*Client, error) {
	c := &Client{
		HTTP:     httpClient,
		APIKey:   os.Getenv("OPENSUBTITLES_API_KEY"),
		Username: os.Getenv("OPENSUBTITLES_USERNAME"),
		Password: os.Getenv("OPENSUBTITLES_PASSWORD"),
		base:     BaseURL,
	}
	if c.APIKey == "" {
		return nil, ErrNoAPIKey
	}
	return c, nil
}

// Query describes the film we want subtitles for.
type Query struct {
	IMDbID    string // "tt0133093" or "0133093"
	Title     string // used when IMDbID is empty
	Year      int
	MovieHash string // OpenSubtitles hash of the video file (optional)
	Language  string // "en", "fr"
}

type Subtitle struct {
	FileID         int
	FileName       string
	Release        string
	Language       string
	Downloads      int
	HashMatch      bool
	HearingImpaird bool
	AITranslated   bool
	MachineTrans   bool
}

type searchResponse struct {
	Data []struct {
		Attributes struct {
			Language          string `json:"language"`
			DownloadCount     int    `json:"download_count"`
			HearingImpaired   bool   `json:"hearing_impaired"`
			AITranslated      bool   `json:"ai_translated"`
			MachineTranslated bool   `json:"machine_translated"`
			Release           string `json:"release"`
			MovieHashMatch    bool   `json:"moviehash_match"`
			Files             []struct {
				FileID   int    `json:"file_id"`
				FileName string `json:"file_name"`
			} `json:"files"`
		} `json:"attributes"`
	} `json:"data"`
}

// Search returns subtitles for q, best candidates first.
func (c *Client) Search(q Query) ([]Subtitle, error) {
	c.ensureLogin() // OpenSubtitles may require the token to search too
	v := url.Values{}
	v.Set("languages", q.Language)
	v.Set("type", "movie")
	if id := strings.TrimPrefix(strings.ToLower(q.IMDbID), "tt"); id != "" {
		n, err := strconv.Atoi(id)
		if err != nil {
			return nil, fmt.Errorf("identifiant IMDb invalide: %q", q.IMDbID)
		}
		v.Set("imdb_id", strconv.Itoa(n))
	} else if q.Title != "" {
		v.Set("query", q.Title)
		if q.Year > 0 {
			v.Set("year", strconv.Itoa(q.Year))
		}
	} else {
		return nil, fmt.Errorf("ni identifiant IMDb ni titre pour chercher les sous-titres")
	}
	if q.MovieHash != "" {
		v.Set("moviehash", q.MovieHash)
	}

	var sr searchResponse
	if err := c.do(http.MethodGet, "/subtitles?"+v.Encode(), nil, &sr); err != nil {
		if c.LoginErr != nil {
			return nil, fmt.Errorf("%w (et %v)", err, c.LoginErr)
		}
		return nil, err
	}

	var subs []Subtitle
	for _, d := range sr.Data {
		a := d.Attributes
		if len(a.Files) == 0 || !strings.EqualFold(a.Language, q.Language) {
			continue
		}
		subs = append(subs, Subtitle{
			FileID:         a.Files[0].FileID,
			FileName:       a.Files[0].FileName,
			Release:        a.Release,
			Language:       a.Language,
			Downloads:      a.DownloadCount,
			HashMatch:      a.MovieHashMatch,
			HearingImpaird: a.HearingImpaired,
			AITranslated:   a.AITranslated,
			MachineTrans:   a.MachineTranslated,
		})
	}
	sort.SliceStable(subs, func(i, j int) bool { return rank(subs[i]) > rank(subs[j]) })
	return subs, nil
}

// rank scores a subtitle: exact file match first, then YTS/YIFY releases,
// human translations, non-SDH, and finally popularity.
func rank(s Subtitle) int {
	score := 0
	if s.HashMatch {
		score += 1_000_000_000
	}
	rel := strings.ToLower(s.Release + " " + s.FileName)
	if strings.Contains(rel, "yts") || strings.Contains(rel, "yify") {
		score += 100_000_000
	}
	if !s.AITranslated && !s.MachineTrans {
		score += 10_000_000
	}
	if !s.HearingImpaird {
		score += 1_000_000
	}
	if s.Downloads > 999_999 {
		return score + 999_999
	}
	return score + s.Downloads
}

// Download fetches the subtitle file content (SRT, UTF-8).
func (c *Client) Download(s Subtitle) ([]byte, error) {
	c.ensureLogin()

	var dr struct {
		Link      string `json:"link"`
		Remaining int    `json:"remaining"`
		Message   string `json:"message"`
	}
	body := map[string]any{"file_id": s.FileID, "sub_format": "srt"}
	if err := c.do(http.MethodPost, "/download", body, &dr); err != nil {
		if c.LoginErr != nil {
			return nil, fmt.Errorf("%w (et %v)", err, c.LoginErr)
		}
		return nil, err
	}
	if dr.Link == "" {
		return nil, fmt.Errorf("OpenSubtitles: pas de lien de téléchargement (%s)", dr.Message)
	}

	resp, err := c.HTTP.Get(dr.Link)
	if err != nil {
		return nil, fmt.Errorf("téléchargement du sous-titre: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("téléchargement du sous-titre: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 5<<20))
}

// ensureLogin logs in once, with the account when there is one. A failed
// login is not fatal: the API key alone allows a few anonymous requests;
// LoginErr says why, next to the error of a refused request.
func (c *Client) ensureLogin() {
	if c.token == "" && c.Username != "" && c.LoginErr == nil {
		c.LoginErr = c.login()
	}
}

func (c *Client) login() error {
	var lr struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	body := map[string]string{"username": c.Username, "password": c.Password}
	if err := c.do(http.MethodPost, "/login", body, &lr); err != nil {
		return fmt.Errorf("connexion OpenSubtitles: %w", err)
	}
	c.token = lr.Token
	if lr.BaseURL != "" {
		c.base = "https://" + strings.TrimSuffix(strings.TrimPrefix(lr.BaseURL, "https://"), "/") + "/api/v1"
	}
	return nil
}

func (c *Client) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Api-Key", c.APIKey)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("appel OpenSubtitles: %w", err)
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
			Errors  []string
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Message
		if msg == "" && len(e.Errors) > 0 {
			msg = strings.Join(e.Errors, ", ")
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && path == "/login":
			return ErrBadLogin
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return &QuotaError{ResetAt: time.Now().Add(quotaWait), Message: msg, Refused: true}
		case 406, http.StatusTooManyRequests:
			return quotaError(resp.StatusCode, data, msg)
		}
		return fmt.Errorf("OpenSubtitles a répondu %s %s", resp.Status, msg)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("réponse OpenSubtitles illisible: %w", err)
	}
	return nil
}

// QuotaError means OpenSubtitles does not serve subtitles for now: the quota
// is used up, or access is refused (Refused). The film waits and is tried
// again after ResetAt, rather than being made without subtitles.
type QuotaError struct {
	ResetAt time.Time
	Message string
	Refused bool // 401/403: OpenSubtitles also answers it when it throttles
}

// quotaWait is how long a film waits when OpenSubtitles gives no reset time
// (access refused, unknown quota answer): its daily quota resets in 24h.
const quotaWait = 24 * time.Hour

func (e *QuotaError) Error() string {
	at := e.ResetAt.Local().Format("15h04 (02/01)")
	if e.Refused {
		why := ""
		if e.Message != "" {
			why = " : " + e.Message
		}
		return fmt.Sprintf("OpenSubtitles refuse l'accès%s, nouvel essai à %s (si ça dure, vérifie la clé API et les identifiants)", why, at)
	}
	return fmt.Sprintf("quota OpenSubtitles atteint, réinitialisation à %s", at)
}

// quotaError builds a QuotaError from a 406 (daily quota: reset_time_utc)
// or 429 (too many requests in a short time) answer.
func quotaError(status int, data []byte, msg string) *QuotaError {
	var q struct {
		ResetTimeUTC time.Time `json:"reset_time_utc"`
	}
	_ = json.Unmarshal(data, &q)
	switch {
	case !q.ResetTimeUTC.IsZero():
		return &QuotaError{ResetAt: q.ResetTimeUTC, Message: msg}
	case status == http.StatusTooManyRequests:
		return &QuotaError{ResetAt: time.Now().Add(time.Minute), Message: msg}
	}
	return &QuotaError{ResetAt: time.Now().Add(quotaWait), Message: msg} // unknown: wait for the daily reset
}

// Hash computes the OpenSubtitles movie hash: file size + 64-bit sums of the
// first and last 64 KiB.
func Hash(path string) (string, error) {
	const chunk = 64 * 1024
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := st.Size()
	if size < chunk*2 {
		return "", fmt.Errorf("fichier trop petit pour calculer l'empreinte")
	}

	h := uint64(size)
	buf := make([]byte, chunk)
	for _, off := range []int64{0, size - chunk} {
		if _, err := f.ReadAt(buf, off); err != nil {
			return "", err
		}
		for i := 0; i < chunk; i += 8 {
			h += binary.LittleEndian.Uint64(buf[i:])
		}
	}
	return fmt.Sprintf("%016x", h), nil
}
