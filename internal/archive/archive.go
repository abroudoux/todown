// Package archive searches Internet Archive for a film YTS does not have,
// picks the video files worth downloading and says whether the match is sure.
package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/abroudoux/todown/internal/version"
)

// BaseURL is the archive.org site; tests replace it.
var BaseURL = "https://archive.org"

const (
	// MinHeight is the smallest video height kept, in pixels.
	MinHeight = 480
	// RuntimeSlack is how far the videos' total length may be from the film's
	// runtime for a match to be sure, in minutes.
	RuntimeSlack = 5
	// SearchRows is the number of search hits whose metadata is read.
	SearchRows = 10
	// MaxCandidates is the number of items Find returns at most.
	MaxCandidates = 3
)

// File is one file of an archive.org item. Length is in seconds.
type File struct {
	Name, Source, Format string
	Height               int
	Length               float64
	Size                 int64
}

// Item is an archive.org item.
type Item struct {
	ID, Title string
	Year      int
	Downloads int
	Files     []File
}

// Want is the film looked for. Runtime is in minutes, 0 when unknown.
type Want struct {
	Title, OriginalTitle string
	Year, Runtime        int
}

// Candidate is an item with the videos kept from it. Height is the smallest
// height among Videos, Size the sum of their sizes.
type Candidate struct {
	Item   Item
	Videos []File
	Height int
	Size   int64
	Sure   bool
}

// TorrentURL is the .torrent of item id.
func TorrentURL(id string) string {
	return BaseURL + "/download/" + url.PathEscape(id) + "/" + url.PathEscape(id) + "_archive.torrent"
}

// PageURL is the web page of item id.
func PageURL(id string) string { return BaseURL + "/details/" + url.PathEscape(id) }

var videoExts = []string{".mp4", ".mkv", ".avi", ".mov", ".m4v", ".mpeg", ".mpg", ".ogv", ".webm"}

func isVideo(name string) bool {
	n := strings.ToLower(name)
	for _, e := range videoExts {
		if strings.HasSuffix(n, e) {
			return true
		}
	}
	return false
}

// Videos picks the video files of it worth downloading: originals of at least
// MinHeight; derivatives only when there is no original video, then the tallest
// one. Originals of the same length (within 1 %) are the same film, only the
// tallest is kept. The result is sorted by name.
func Videos(it Item) []File {
	var originals, derivatives []File
	for _, f := range it.Files {
		if !isVideo(f.Name) || f.Height < MinHeight {
			continue
		}
		if f.Source == "original" {
			originals = append(originals, f)
		} else {
			derivatives = append(derivatives, f)
		}
	}
	// A low original still counts as an original video: derivatives do not
	// replace it. An original of unknown height does not count.
	hasOriginal := len(originals) > 0
	if !hasOriginal {
		for _, f := range it.Files {
			if isVideo(f.Name) && f.Source == "original" && f.Height > 0 {
				hasOriginal = true
				break
			}
		}
	}
	if !hasOriginal {
		if len(derivatives) == 0 {
			return nil
		}
		best := derivatives[0]
		for _, f := range derivatives[1:] {
			if f.Height > best.Height {
				best = f
			}
		}
		return []File{best}
	}
	sort.SliceStable(originals, func(i, j int) bool { return originals[i].Height > originals[j].Height })
	var kept []File
	for _, f := range originals {
		dup := false
		for _, k := range kept {
			if f.Length > 0 && k.Length > 0 && math.Abs(f.Length-k.Length) <= 0.01*math.Max(f.Length, k.Length) {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, f)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	return kept
}

var (
	bracketRe  = regexp.MustCompile(`\[[^\]]*\]`)
	durationRe = regexp.MustCompile(`\b\d{1,2}:\d{2}(:\d{2})?\b`)
	trailYear  = regexp.MustCompile(`\s\(?\d{4}\)?\s*$`)
)

// CleanTitle normalizes a title for comparison: lower case, bracketed parts,
// stars, a trailing year and durations removed, punctuation turned into spaces.
func CleanTitle(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("’", "'", "‘", "'", "ʼ", "'").Replace(s)
	s = bracketRe.ReplaceAllString(s, " ")
	s = strings.Map(func(r rune) rune {
		if r == '★' || r == '☆' {
			return ' '
		}
		return r
	}, s)
	s = durationRe.ReplaceAllString(s, " ")
	for {
		t := trailYear.ReplaceAllString(strings.TrimSpace(s), "")
		if t == strings.TrimSpace(s) || strings.TrimSpace(t) == "" {
			break
		}
		s = t
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		if r == '\'' {
			return -1
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func get(ctx context.Context, hc *http.Client, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "todown/"+version.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("appel archive.org: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("archive.org a répondu %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 20<<20)).Decode(v); err != nil {
		return fmt.Errorf("réponse archive.org illisible: %w", err)
	}
	return nil
}

// flex reads a JSON number or string, or the first of an array of them.
func flex(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	var many []json.RawMessage
	if json.Unmarshal(raw, &many) == nil && len(many) > 0 {
		return flex(many[0])
	}
	return ""
}

func toInt(s string) int {
	if len(s) > 4 && strings.Contains(s, "-") {
		s = s[:4]
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int(f)
}

// toSeconds reads "5514.09" or "1:29:33".
func toSeconds(s string) float64 {
	if strings.Contains(s, ":") {
		total := 0.0
		for _, p := range strings.Split(s, ":") {
			f, err := strconv.ParseFloat(p, 64)
			if err != nil {
				return 0
			}
			total = total*60 + f
		}
		return total
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

var luceneSpecial = regexp.MustCompile(`[^\p{L}\p{N}' ]+`)

func searchQuery(w Want) string {
	title := strings.Join(strings.Fields(luceneSpecial.ReplaceAllString(w.Title, " ")), " ")
	title = strings.ToLower(title) // AND, OR, NOT in a title are not operators
	return fmt.Sprintf("title:(%s) AND year:%d AND mediatype:movies", title, w.Year)
}

type hit struct {
	ID        string
	Title     string
	Year      int
	Downloads int
}

func search(ctx context.Context, hc *http.Client, w Want) ([]hit, error) {
	q := url.Values{}
	q.Set("q", searchQuery(w))
	q.Add("fl[]", "identifier")
	q.Add("fl[]", "title")
	q.Add("fl[]", "year")
	q.Add("fl[]", "downloads")
	q.Add("sort[]", "downloads desc")
	q.Set("rows", strconv.Itoa(SearchRows))
	q.Set("output", "json")
	var body struct {
		Response struct {
			Docs []struct {
				Identifier json.RawMessage `json:"identifier"`
				Title      json.RawMessage `json:"title"`
				Year       json.RawMessage `json:"year"`
				Downloads  json.RawMessage `json:"downloads"`
			} `json:"docs"`
		} `json:"response"`
	}
	if err := get(ctx, hc, BaseURL+"/advancedsearch.php?"+q.Encode(), &body); err != nil {
		return nil, err
	}
	var hits []hit
	for _, d := range body.Response.Docs {
		id := flex(d.Identifier)
		if id == "" {
			continue
		}
		hits = append(hits, hit{id, flex(d.Title), toInt(flex(d.Year)), toInt(flex(d.Downloads))})
	}
	return hits, nil
}

func metadata(ctx context.Context, hc *http.Client, id string) (Item, error) {
	var body struct {
		Metadata map[string]json.RawMessage `json:"metadata"`
		Files    []struct {
			Name   string          `json:"name"`
			Source string          `json:"source"`
			Format string          `json:"format"`
			Height json.RawMessage `json:"height"`
			Length json.RawMessage `json:"length"`
			Size   json.RawMessage `json:"size"`
		} `json:"files"`
	}
	if err := get(ctx, hc, BaseURL+"/metadata/"+url.PathEscape(id), &body); err != nil {
		return Item{}, err
	}
	if len(body.Metadata) == 0 && len(body.Files) == 0 {
		return Item{}, errors.New("élément archive.org introuvable")
	}
	it := Item{ID: id, Title: flex(body.Metadata["title"]), Year: toInt(flex(body.Metadata["year"]))}
	if it.Year == 0 {
		it.Year = toInt(flex(body.Metadata["date"]))
	}
	for _, f := range body.Files {
		it.Files = append(it.Files, File{
			Name: f.Name, Source: f.Source, Format: f.Format,
			Height: toInt(flex(f.Height)),
			Length: toSeconds(flex(f.Length)),
			Size:   int64(toInt64(flex(f.Size))),
		})
	}
	return it, nil
}

func toInt64(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, _ := strconv.ParseFloat(s, 64)
		return int64(f)
	}
	return n
}

func candidate(it Item, w Want) (Candidate, bool) {
	vs := Videos(it)
	if len(vs) == 0 {
		return Candidate{}, false
	}
	c := Candidate{Item: it, Videos: vs, Height: vs[0].Height}
	var total float64
	for _, v := range vs {
		if v.Height < c.Height {
			c.Height = v.Height
		}
		c.Size += v.Size
		total += v.Length
	}
	title := CleanTitle(it.Title)
	titleOK := title != "" && (title == CleanTitle(w.Title) || (w.OriginalTitle != "" && title == CleanTitle(w.OriginalTitle)))
	c.Sure = titleOK && it.Year == w.Year && w.Runtime > 0 &&
		math.Abs(total/60-float64(w.Runtime)) <= RuntimeSlack
	return c, true
}

// Find searches archive.org for w and returns at most MaxCandidates items with
// a usable video, best first (sure ones, then tallest, then most downloaded). Items whose
// metadata cannot be read are skipped; when ctx ends, what was found so far is
// returned. An error means the search itself failed.
func Find(ctx context.Context, hc *http.Client, w Want) ([]Candidate, error) {
	if CleanTitle(w.Title) == "" || w.Year == 0 {
		return nil, nil
	}
	out, err := collect(ctx, hc, w, w.Title)
	if err != nil {
		return nil, err
	}
	// Nothing under the Letterboxd title: one more search on the original
	// title, when it differs.
	if len(out) == 0 && w.OriginalTitle != "" && ctx.Err() == nil &&
		CleanTitle(w.OriginalTitle) != CleanTitle(w.Title) && CleanTitle(w.OriginalTitle) != "" {
		if out, err = collect(ctx, hc, w, w.OriginalTitle); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sure != out[j].Sure {
			return out[i].Sure
		}
		if out[i].Height != out[j].Height {
			return out[i].Height > out[j].Height
		}
		return out[i].Item.Downloads > out[j].Item.Downloads
	})
	if len(out) > MaxCandidates {
		out = out[:MaxCandidates]
	}
	return out, nil
}

// collect searches archive.org for title and reads the metadata of each hit,
// judging the items against w.
func collect(ctx context.Context, hc *http.Client, w Want, title string) ([]Candidate, error) {
	q := w
	q.Title = title
	hits, err := search(ctx, hc, q)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, h := range hits {
		if ctx.Err() != nil {
			break
		}
		it, err := metadata(ctx, hc, h.ID)
		if err != nil {
			continue
		}
		it.Downloads = h.Downloads
		if it.Title == "" {
			it.Title = h.Title
		}
		if it.Year == 0 {
			it.Year = h.Year
		}
		if c, ok := candidate(it, w); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// Load reads one item by identifier and selects its videos like Find. It fails
// when the item has no video of at least MinHeight.
func Load(ctx context.Context, hc *http.Client, id string, w Want) (Candidate, error) {
	it, err := metadata(ctx, hc, id)
	if err != nil {
		return Candidate{}, err
	}
	c, ok := candidate(it, w)
	if !ok {
		return Candidate{}, fmt.Errorf("aucune vidéo d'au moins %dp dans cet élément archive.org", MinHeight)
	}
	return c, nil
}

// HumanSize writes n bytes like YTS sizes: "1.40 GB", "850.00 MB".
func HumanSize(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
}
