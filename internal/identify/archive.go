package identify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ArchiveURL is the archive.org metadata API, followed by an item identifier.
var ArchiveURL = "https://archive.org/metadata/"

// ArchiveOrg asks archive.org for the metadata of item id: title, year (or
// date) and the IMDb ID of its urn:imdb external identifier.
func ArchiveOrg(ctx context.Context, hc *http.Client, id string) (Guess, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ArchiveURL+url.PathEscape(id), nil)
	if err != nil {
		return Guess{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Guess{}, fmt.Errorf("appel archive.org: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Guess{}, fmt.Errorf("archive.org a répondu %s", resp.Status)
	}
	var body struct {
		Metadata map[string]json.RawMessage `json:"metadata"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 5<<20)).Decode(&body); err != nil {
		return Guess{}, fmt.Errorf("réponse archive.org illisible: %w", err)
	}
	md := body.Metadata
	g := Guess{From: "archive.org"}
	if v := values(md["title"]); len(v) > 0 {
		g.Title = strings.TrimSpace(v[0])
	}
	for _, key := range []string{"year", "date"} {
		if v := values(md[key]); g.Year == 0 && len(v) > 0 && len(v[0]) >= 4 {
			g.Year, _ = strconv.Atoi(v[0][:4])
		}
	}
	for _, v := range values(md["external-identifier"]) {
		if m := urnIMDbRe.FindStringSubmatch(v); m != nil {
			g.IMDbID = strings.ToLower(m[1])
			break
		}
	}
	if g.IMDbID == "" {
		g.IMDbID = FromText(strings.Join(values(md["description"]), "\n")).IMDbID
	}
	if g.empty() {
		return Guess{}, errors.New("élément archive.org introuvable")
	}
	return g, nil
}

// values reads a metadata field, which archive.org gives as a string or as an
// array of strings.
func values(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}
