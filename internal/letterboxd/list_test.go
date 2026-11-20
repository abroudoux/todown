package letterboxd

import "testing"

func TestNormalizeListURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://letterboxd.com/dave/list/best-of-2026/":        "https://letterboxd.com/dave/list/best-of-2026/",
		"https://letterboxd.com/dave/list/best-of-2026/page/3/": "https://letterboxd.com/dave/list/best-of-2026/",
		"https://www.letterboxd.com/dave/watchlist":             "https://letterboxd.com/dave/watchlist/",
	} {
		got, err := NormalizeListURL(in)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"https://letterboxd.com/film/the-matrix/", "https://example.com/dave/watchlist/"} {
		if _, err := NormalizeListURL(bad); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

func TestParseListPage(t *testing.T) {
	page := `<div class="react-component" data-item-name="The Matrix (1999)" data-item-slug="the-matrix" data-target-link="/film/the-matrix/"></div>
<div data-target-link="/film/heat-1995/" data-item-name="Heat &amp; Co (1995)"></div>
<div data-target-link="/film/the-matrix/"></div>`
	var items []ListItem
	seen := map[string]bool{}
	for _, tag := range itemRe.FindAllStringSubmatch(page, -1) {
		if seen[tag[1]] {
			continue
		}
		seen[tag[1]] = true
		it := ListItem{Slug: tag[1]}
		if n := itemNameRe.FindStringSubmatch(tag[0]); n != nil {
			it.Name = n[1]
		}
		items = append(items, it)
	}
	if len(items) != 2 || items[0].Slug != "the-matrix" || items[1].Slug != "heat-1995" {
		t.Fatalf("got %+v", items)
	}
}
