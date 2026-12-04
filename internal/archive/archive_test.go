package archive

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func names(fs []File) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out
}

func TestVideosOriginalsAtLeast480(t *testing.T) {
	it := Item{Files: []File{
		{Name: "a.mp4", Source: "original", Format: "MPEG4", Height: 720, Length: 5000},
		{Name: "a.ogv", Source: "derivative", Format: "Ogg Video", Height: 300, Length: 5000},
		{Name: "a.jpg", Source: "original", Format: "JPEG"},
	}}
	if got := names(Videos(it)); !reflect.DeepEqual(got, []string{"a.mp4"}) {
		t.Fatalf("got %v", got)
	}
	low := Item{Files: []File{{Name: "b.mp4", Source: "original", Height: 360, Length: 5000}}}
	if got := Videos(low); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestVideosDerivativeWhenNoOriginal(t *testing.T) {
	it := Item{Files: []File{
		{Name: "a.ogv", Source: "derivative", Height: 480, Length: 5000},
		{Name: "a.mp4", Source: "derivative", Height: 720, Length: 5000},
	}}
	if got := names(Videos(it)); !reflect.DeepEqual(got, []string{"a.mp4"}) {
		t.Fatalf("got %v", got)
	}
}

func TestVideosDropsSameLengthDuplicates(t *testing.T) {
	it := Item{Files: []File{
		{Name: "f.mp4", Source: "original", Height: 720, Length: 5530},
		{Name: "f.mkv", Source: "original", Height: 1080, Length: 5514},
	}}
	if got := names(Videos(it)); !reflect.DeepEqual(got, []string{"f.mkv"}) {
		t.Fatalf("got %v", got)
	}
}

func TestVideosEpisodes(t *testing.T) {
	it := Item{Files: []File{
		{Name: "d.mp4", Source: "original", Height: 720, Length: 3000},
		{Name: "b.mp4", Source: "original", Height: 720, Length: 5000},
		{Name: "a.mp4", Source: "original", Height: 720, Length: 7000},
		{Name: "c.mp4", Source: "original", Height: 720, Length: 9000},
	}}
	if got := names(Videos(it)); !reflect.DeepEqual(got, []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"}) {
		t.Fatalf("got %v", got)
	}
}

func TestCleanTitle(t *testing.T) {
	cases := map[string]string{
		"Nosferatu A Symphony Of Horror 1922 ★★★★ [1:29:33]": "nosferatu a symphony of horror",
		"Fanny and Alexander (Complete TV Version) (1982)":   "fanny and alexander complete tv version",
		"Les Enfants du paradis":                             "les enfants du paradis",
	}
	for in, want := range cases {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
	if CleanTitle("L'Atalante") != CleanTitle("L’Atalante") {
		t.Error("apostrophes differ")
	}
}

type fakeItem struct {
	id, title, year string
	downloads       int
	height          int
	length          float64
	broken          bool
	onlyFor         string // returned by the search only when its query contains this
}

func fakeArchive(t *testing.T, items []fakeItem, query *string, ua *string) {
	t.Helper()
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*query = r.URL.Query().Get("q")
		*ua = r.UserAgent()
		mu.Unlock()
		var docs []string
		for _, it := range items {
			if it.onlyFor != "" && !strings.Contains(*query, it.onlyFor) {
				continue
			}
			docs = append(docs, fmt.Sprintf(`{"identifier":%q,"title":%q,"year":%s,"downloads":%d}`, it.id, it.title, it.year, it.downloads))
		}
		fmt.Fprintf(w, `{"response":{"docs":[%s]}}`, strings.Join(docs, ","))
	})
	mux.HandleFunc("/metadata/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/metadata/")
		for _, it := range items {
			if it.id != id {
				continue
			}
			if it.broken {
				http.Error(w, "boom", 500)
				return
			}
			fmt.Fprintf(w, `{"metadata":{"title":%q,"year":%q},"files":[{"name":"%s.mp4","source":"original","format":"MPEG4","height":"%d","length":"%v","size":"1000"},{"name":"%s.jpg","source":"original","format":"JPEG"}]}`,
				it.title, strings.Trim(it.year, `"`), it.id, it.height, it.length, it.id)
			return
		}
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := BaseURL
	BaseURL = srv.URL
	t.Cleanup(func() { BaseURL = old })
}

func find(t *testing.T, items []fakeItem, w Want) []Candidate {
	t.Helper()
	var q, ua string
	fakeArchive(t, items, &q, &ua)
	c, err := Find(context.Background(), http.DefaultClient, w)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFindSureNeedsTitleYearAndRuntime(t *testing.T) {
	items := []fakeItem{{id: "nos", title: "Nosferatu (1922)", year: `"1922"`, downloads: 5, height: 720, length: 5373}}
	cases := []struct {
		name string
		w    Want
		sure bool
	}{
		{"all match", Want{Title: "Nosferatu", Year: 1922, Runtime: 89}, true},
		{"runtime off", Want{Title: "Nosferatu", Year: 1922, Runtime: 120}, false},
		{"no runtime", Want{Title: "Nosferatu", Year: 1922}, false},
		{"original title", Want{Title: "Nosferatu le vampire", OriginalTitle: "Nosferatu", Year: 1922, Runtime: 89}, true},
		{"other title", Want{Title: "Dracula", Year: 1922, Runtime: 89}, false},
		{"other year", Want{Title: "Nosferatu", Year: 1921, Runtime: 89}, false},
	}
	for _, c := range cases {
		got := find(t, items, c.w)
		if len(got) != 1 || got[0].Sure != c.sure {
			t.Errorf("%s: got %+v, want sure=%v", c.name, got, c.sure)
		}
	}
}

func TestFindOrderAndLimit(t *testing.T) {
	items := []fakeItem{
		{id: "a", title: "X", year: "1922", downloads: 10, height: 480, length: 100},
		{id: "b", title: "X", year: "1922", downloads: 50, height: 720, length: 100},
		{id: "c", title: "X", year: "1922", downloads: 20, height: 720, length: 100},
		{id: "low", title: "X", year: "1922", downloads: 999, height: 360, length: 100},
		{id: "d", title: "X", year: "1922", downloads: 5, height: 1080, length: 100},
		{id: "bad", title: "X", year: "1922", downloads: 1, broken: true},
	}
	got := find(t, items, Want{Title: "X", Year: 1922})
	var ids []string
	for _, c := range got {
		ids = append(ids, c.Item.ID)
	}
	if !reflect.DeepEqual(ids, []string{"d", "b", "c"}) {
		t.Fatalf("got %v", ids)
	}
	if got[0].Height != 1080 || got[0].Size != 1000 {
		t.Fatalf("got %+v", got[0])
	}
}

func TestFindRequest(t *testing.T) {
	var q, ua string
	fakeArchive(t, nil, &q, &ua)
	if _, err := Find(context.Background(), http.DefaultClient, Want{Title: "Nosferatu", Year: 1922}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"title:(", "year:1922", "mediatype:movies"} {
		if !strings.Contains(q, s) {
			t.Errorf("query %q lacks %q", q, s)
		}
	}
	if !strings.HasPrefix(ua, "todown/") {
		t.Errorf("User-Agent %q", ua)
	}
}

func TestLoad(t *testing.T) {
	items := []fakeItem{
		{id: "ok", title: "Nosferatu", year: `"1922"`, height: 720, length: 5373},
		{id: "low", title: "Nosferatu", year: `"1922"`, height: 360, length: 5373},
	}
	var q, ua string
	fakeArchive(t, items, &q, &ua)
	c, err := Load(context.Background(), http.DefaultClient, "ok", Want{Title: "Nosferatu", Year: 1922, Runtime: 89})
	if err != nil || !c.Sure || len(c.Videos) != 1 || c.Item.Year != 1922 {
		t.Fatalf("got %+v, %v", c, err)
	}
	if _, err := Load(context.Background(), http.DefaultClient, "low", Want{}); err == nil {
		t.Fatal("want error for 360p")
	}
}

func TestURLs(t *testing.T) {
	if got := TorrentURL("x"); got != BaseURL+"/download/x/x_archive.torrent" {
		t.Error(got)
	}
	if got := PageURL("x"); got != BaseURL+"/details/x" {
		t.Error(got)
	}
}

func TestVideosUnknownHeightOriginalDoesNotBlockDerivative(t *testing.T) {
	it := Item{Files: []File{
		{Name: "a.avi", Source: "original", Format: "AVI"},
		{Name: "a.mp4", Source: "derivative", Format: "MPEG4", Height: 480, Length: 5000},
	}}
	if got := names(Videos(it)); !reflect.DeepEqual(got, []string{"a.mp4"}) {
		t.Fatalf("got %v", got)
	}
}

func TestFindNoRequestWithoutTitleOrYear(t *testing.T) {
	var q, ua string
	fakeArchive(t, []fakeItem{{id: "a", title: "X", year: "1922", height: 720, length: 100}}, &q, &ua)
	for _, w := range []Want{{Title: "", Year: 1922}, {Title: "[1922]", Year: 1922}, {Title: "X", Year: 0}} {
		got, err := Find(context.Background(), http.DefaultClient, w)
		if err != nil || len(got) != 0 {
			t.Errorf("%+v: got %v, %v", w, got, err)
		}
	}
	if q != "" {
		t.Fatalf("a request was sent: %q", q)
	}
}

func TestFindQueryLowerCasesTitle(t *testing.T) {
	var q, ua string
	fakeArchive(t, nil, &q, &ua)
	if _, err := Find(context.Background(), http.DefaultClient, Want{Title: "Romeo AND Juliet NOT OR", Year: 1968}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "title:(romeo and juliet not or)") {
		t.Fatalf("query %q", q)
	}
}

func TestFindParsesOddMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"response":{"docs":[{"identifier":"odd","title":"Odd Film","year":1950,"downloads":7}]}}`)
	})
	mux.HandleFunc("/metadata/odd", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"metadata":{"title":"Odd Film","year":["1950","1951"]},"files":[
			{"name":"odd.mp4","source":"original","format":"MPEG4","height":"720","length":"1:29:33","size":"100"},
			{"name":"odd_extra.mkv","source":"original","format":"Matroska"},
			{"name":"odd.jpg","source":"original","format":"JPEG"}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	old := BaseURL
	BaseURL = srv.URL
	defer func() { BaseURL = old }()
	got, err := Find(context.Background(), http.DefaultClient, Want{Title: "Odd Film", Year: 1950, Runtime: 90})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	c := got[0]
	if c.Item.Year != 1950 || len(c.Videos) != 1 || c.Videos[0].Length != 5373 || c.Size != 100 || !c.Sure {
		t.Fatalf("got %+v", c)
	}
}

// HumanSize writes sizes like YTS: GB from 1 GiB, MB below.
func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{
		850 << 20:         "850.00 MB",
		1<<30 - 1:         "1024.00 MB",
		1 << 30:           "1.00 GB",
		1503238553:        "1.40 GB",
		0:                 "0.00 MB",
		5 * (1 << 30) / 2: "2.50 GB",
	} {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, attendu %q", n, got, want)
		}
	}
}

func TestFindSureBeatsTallerUnsure(t *testing.T) {
	items := []fakeItem{
		{id: "u1", title: "X (remake)", year: "1922", downloads: 9, height: 1080, length: 100},
		{id: "u2", title: "X (remake)", year: "1922", downloads: 8, height: 1080, length: 100},
		{id: "u3", title: "X (remake)", year: "1922", downloads: 7, height: 720, length: 100},
		{id: "sure", title: "X", year: "1922", downloads: 1, height: 480, length: 6000},
	}
	got := find(t, items, Want{Title: "X", Year: 1922, Runtime: 100})
	if len(got) != MaxCandidates || got[0].Item.ID != "sure" || !got[0].Sure {
		t.Fatalf("got %+v", got)
	}
}

func TestFindSearchesOriginalTitleWhenNothingFound(t *testing.T) {
	items := []fakeItem{{id: "fa", title: "Fanny och Alexander", year: "1982", downloads: 3, height: 720, length: 18000, onlyFor: "fanny och alexander"}}
	got := find(t, items, Want{Title: "Fanny et Alexandre", OriginalTitle: "Fanny och Alexander", Year: 1982, Runtime: 300})
	if len(got) != 1 || got[0].Item.ID != "fa" || !got[0].Sure {
		t.Fatalf("got %+v", got)
	}
}
