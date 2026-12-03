// Package deeplink handles the todown:// links: a link such as
// todown://add?url=https://letterboxd.com/film/faces/ opens the app on the
// film (or list, or watchlist) to download. Browsers open them (the
// betterboxd extension makes them); the OS hands them to the app: an Apple
// event on macOS (Info.plist declares the scheme), a command-line argument
// on Windows and Linux (Register declares the scheme there).
package deeplink

import (
	"errors"
	"net/url"
	"strings"

	"github.com/abroudoux/todown/internal/letterboxd"
)

// Scheme is the URL scheme of todown links.
const Scheme = "todown"

// Link returns the todown link that opens the app on letterboxdURL.
func Link(letterboxdURL string) string {
	return Scheme + "://add?url=" + url.QueryEscape(letterboxdURL)
}

// Parse returns the Letterboxd link a todown link carries. Only « add »
// links to Letterboxd are accepted: anything else on a page can open a
// todown link, so it never does more than propose that download.
func Parse(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, Scheme) {
		return "", errors.New("ce n'est pas un lien todown")
	}
	action := u.Host
	if action == "" {
		action = strings.Trim(u.Opaque, "/") // todown:add?url=…
	}
	if !strings.EqualFold(strings.Trim(action+u.Path, "/"), "add") {
		return "", errors.New("lien todown inconnu : " + raw)
	}
	link := strings.TrimSpace(u.Query().Get("url"))
	l, err := url.Parse(link)
	if err != nil || (l.Scheme != "https" && l.Scheme != "http") {
		return "", errors.New("lien todown sans lien Letterboxd")
	}
	if err := letterboxd.ValidateURL(link); err != nil {
		return "", err
	}
	return link, nil
}

// Find returns the first todown link among args ("" when none).
func Find(args []string) string {
	for _, a := range args {
		if strings.HasPrefix(strings.ToLower(a), Scheme+":") {
			return a
		}
	}
	return ""
}
