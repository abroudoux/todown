// Package update finds the latest published release of todown.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/version"
)

// APIURL is the "latest release" endpoint (replaced by the tests).
var APIURL = "https://api.github.com/repos/abroudoux/todown/releases/latest"

// ErrNoAsset: the release has no file for this system.
var ErrNoAsset = errors.New("pas de fichier pour ce système dans la dernière version")

type Asset struct {
	Name, URL string
	Size      int64
}

// Release is the latest published version. Version has no leading "v";
// SumsURL is empty when the release has no SHA256SUMS.
type Release struct {
	Version, Notes, PageURL string
	Asset                   Asset
	SumsURL                 string
}

// AssetName is the release file for a system, "" when none is published.
func AssetName(goos, goarch string) string {
	switch goos {
	case "darwin":
		return "todown.dmg"
	case "windows":
		return "todown.exe"
	case "linux":
		return "todown-linux-" + goarch
	}
	return ""
}

type apiRelease struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// Latest reads the latest GitHub release (no token, 15 s at most).
func Latest(ctx context.Context, hc *http.Client) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, APIURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "todown/"+version.Version)
	resp, err := hc.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("GitHub injoignable : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("GitHub a répondu %d", resp.StatusCode)
	}
	var a apiRelease
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return Release{}, fmt.Errorf("réponse de GitHub illisible : %w", err)
	}
	r := Release{Version: strings.TrimPrefix(a.TagName, "v"), Notes: a.Body, PageURL: a.HTMLURL}
	want := AssetName(goos, goarch)
	for _, f := range a.Assets {
		switch {
		case want != "" && f.Name == want:
			r.Asset = Asset{Name: f.Name, URL: f.URL, Size: f.Size}
		case f.Name == "SHA256SUMS":
			r.SumsURL = f.URL
		}
	}
	if r.Asset.Name == "" {
		return Release{}, ErrNoAsset
	}
	return r, nil
}

// Offer reports whether r should be proposed: current is a published
// version, r is newer, and (automatic check only) it was not skipped.
func Offer(current string, r Release, manual bool) bool {
	if !version.IsRelease(current) || version.Compare(r.Version, current) <= 0 {
		return false
	}
	return manual || r.Version != config.Load().UpdateSkipped
}

// Skip remembers v as ignored by automatic checks.
func Skip(v string) error {
	c := config.Load()
	c.UpdateSkipped = v
	return config.Save(c)
}
