package identify

import (
	"html"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	// An IMDb ID is "tt" + 7 or 8 digits, not part of a longer word or number.
	imdbIDRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(tt\d{7,8})(?:[^0-9]|$)`)
	metaTitle  = regexp.MustCompile(`(?s)<title>\s*(.*?)\s*</title>`)
	metaYear   = regexp.MustCompile(`<year>\s*(\d{4})`)
	metaDate   = regexp.MustCompile(`<date>\s*(\d{4})`)
	urnIMDbRe  = regexp.MustCompile(`(?i)urn:imdb:(tt\d{7,8})\b`)
	yearRe     = regexp.MustCompile(`^(?:19|20)\d{2}$`)
	leadTagsRe = regexp.MustCompile(`^(?:\s*\[[^\]]*\])+`)
	episodeRe  = regexp.MustCompile(`(?i)^s\d{1,2}e\d{1,3}$`)
)

// FromText finds the film in free text: an IMDb ID anywhere (also inside an
// imdb.com/title/ link), and in an archive.org _meta.xml its title, year (or
// date) and urn:imdb external identifier. From is "contenu"; callers reading
// the torrent's own comment set it to "torrent".
func FromText(s string) Guess {
	var g Guess
	if m := urnIMDbRe.FindStringSubmatch(s); m != nil {
		g.IMDbID = strings.ToLower(m[1])
	} else if m := imdbIDRe.FindStringSubmatch(s); m != nil {
		g.IMDbID = strings.ToLower(m[1])
	}
	if strings.Contains(s, "<metadata") {
		if m := metaTitle.FindStringSubmatch(s); m != nil {
			g.Title = strings.TrimSpace(html.UnescapeString(m[1]))
		}
		if m := metaYear.FindStringSubmatch(s); m != nil {
			g.Year, _ = strconv.Atoi(m[1])
		} else if m := metaDate.FindStringSubmatch(s); m != nil {
			g.Year, _ = strconv.Atoi(m[1])
		}
	}
	if g.empty() {
		return Guess{}
	}
	g.From = "contenu"
	return g
}

// releaseTags are the words of a release name that are not part of the title.
var releaseTags = map[string]bool{
	"480p": true, "576p": true, "720p": true, "1080p": true, "1080i": true, "2160p": true, "4k": true, "uhd": true,
	"bluray": true, "blu-ray": true, "brrip": true, "bdrip": true, "bdremux": true, "remux": true, "dvdrip": true,
	"dvd": true, "webrip": true, "web-dl": true, "webdl": true, "web": true, "hdtv": true, "hdrip": true,
	"x264": true, "x265": true, "h264": true, "h265": true, "hevc": true, "avc": true, "xvid": true, "divx": true,
	"10bit": true, "hdr": true, "aac": true, "ac3": true, "dts": true, "ddp5": true, "yts": true, "yify": true, "rarbg": true,
	"proper": true, "repack": true, "extended": true, "unrated": true, "remastered": true,
	"multi": true, "vostfr": true, "truefrench": true, "subbed": true,
}

var nameExts = map[string]bool{".mp4": true, ".mkv": true, ".avi": true, ".m4v": true, ".mov": true, ".torrent": true}

// FromName reads a title and a year from a release or file name
// ("Titre.2001.1080p.BluRay.x264-YTS", "Titre (2001)", archive.org's
// "titre-du-film-2001_202511"). The words after the year and the release tags
// are dropped. From is "nom".
func FromName(name string) Guess {
	name = strings.TrimSpace(name)
	if nameExts[strings.ToLower(filepath.Ext(name))] {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	name = strings.NewReplacer(".", " ", "_", " ").Replace(name)
	// archive.org identifiers use dashes between words.
	archiveStyle := !strings.Contains(strings.TrimSpace(name), " ") || (strings.Count(name, "-") >= 3 && name == strings.ToLower(name))
	if archiveStyle {
		name = strings.ReplaceAll(name, "-", " ")
	}
	name = leadTagsRe.ReplaceAllString(name, "")

	// The title ends at the first release tag.
	end := len(name)
	for _, loc := range wordSpans(name) {
		w := strings.ToLower(strings.Trim(name[loc[0]:loc[1]], "()[]"))
		if head, _, _ := strings.Cut(w, "-"); releaseTags[w] || releaseTags[head] || episodeRe.MatchString(w) {
			end = loc[0]
			break
		}
	}
	head := name[:end]

	// The year is the last one before the tags that leaves a title before it.
	var g Guess
	for _, loc := range wordSpans(head) {
		w := strings.Trim(head[loc[0]:loc[1]], "()[]")
		if !yearRe.MatchString(w) {
			continue
		}
		if title := cleanTitle(head[:loc[0]]); title != "" {
			g.Title = title
			g.Year, _ = strconv.Atoi(w)
		}
	}
	if g.Year == 0 {
		g.Title = cleanTitle(head)
	}
	if g.Title == "" {
		return Guess{}
	}
	if archiveStyle && g.Title == strings.ToLower(g.Title) {
		g.Title = titleCase(g.Title)
	}
	g.From = "nom"
	return g
}

// CleanName returns the title part of a release or file name, without the
// year, the release tags and what follows them.
func CleanName(name string) string { return FromName(name).Title }

// wordSpans returns the byte offsets of the space-separated words of s.
func wordSpans(s string) [][2]int {
	var spans [][2]int
	start := -1
	for i, r := range s {
		if r == ' ' {
			if start >= 0 {
				spans = append(spans, [2]int{start, i})
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		spans = append(spans, [2]int{start, len(s)})
	}
	return spans
}

func cleanTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimFunc(s, func(r rune) bool { return r == '(' || r == '[' || r == '-' || unicode.IsSpace(r) })
}

func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}
