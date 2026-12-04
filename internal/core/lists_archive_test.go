package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/lists"
)

const muetsList = "https://letterboxd.com/u/list/muets/"

// archiveList serves, on top of archiveWeb, the list "Muets" holding only
// Nosferatu (absent from YTS), and returns the list folder.
func archiveList(t *testing.T, c *Core) (*web, string, string) {
	t.Helper()
	w := archiveWeb(t, c)
	w.set("letterboxd.com/u/list/muets/", `<meta property="og:title" content="Muets">
<div data-target-link="/film/nosferatu/" data-item-name="Nosferatu (1922)"></div>`)
	parent := t.TempDir()
	return w, parent, filepath.Join(parent, "Muets")
}

func onlyMissing(t *testing.T) lists.Missing {
	t.Helper()
	s, err := lists.Load()
	if err != nil || len(s.Missing) != 1 {
		t.Fatalf("non téléchargés = %+v (%v)", s, err)
	}
	return s.Missing[0]
}

func TestImportListArchiveSureStarts(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w, parent, dir := archiveList(t, c)
	setItem(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "5640", Size: "1048576000"}})
	_, h := iaTorrent(t, w, nosfID, []tfile{{[]string{"film.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})

	r, err := c.ImportList(context.Background(), muetsList, parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Started != 1 || r.Missing != 0 {
		t.Fatalf("rapport = %+v", r)
	}
	if j := job(t, h); j.OutDir != dir || j.Title != "Nosferatu" {
		t.Fatalf("job = %+v", j)
	}
	if s, _ := lists.Load(); len(s.Missing) != 0 {
		t.Fatalf("non téléchargés = %+v", s.Missing)
	}
}

func TestImportListArchiveProposedIsMissing(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w, parent, dir := archiveList(t, c)
	// Runtime far from Letterboxd's: found by the title only.
	setItem(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "3000", Size: "1048576000"}})

	r, err := c.ImportList(context.Background(), muetsList, parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Started != 0 || r.Missing != 1 || len(eng.added) != 0 {
		t.Fatalf("rapport = %+v, ajouts = %+v", r, eng.added)
	}
	m := onlyMissing(t)
	if m.Reason != "Trouvé sur Internet Archive, à vérifier" || m.Archive != "ia:"+nosfID || m.Dir != dir ||
		m.Film != nosfLink || m.Name != "Nosferatu (1922)" || m.Slug != "nosferatu" {
		t.Fatalf("non téléchargé = %+v", m)
	}
	for _, h := range w.hitList() {
		if strings.HasSuffix(h, "_archive.torrent") {
			t.Fatal("torrent d'un élément proposé téléchargé")
		}
	}
}

func TestImportListNoArchiveKeepsReason(t *testing.T) {
	isolate(t)
	c, _, _ := newTest(t, newFakeEngine())
	w, parent, dir := archiveList(t, c)
	w.set("archive.test/advancedsearch.php", `{"response":{"docs":[]}}`)

	if _, err := c.ImportList(context.Background(), muetsList, parent, nil); err != nil {
		t.Fatal(err)
	}
	if m := onlyMissing(t); m.Reason != "pas sur YTS" || m.Archive != "" || m.Dir != dir || m.Film != nosfLink {
		t.Fatalf("non téléchargé = %+v", m)
	}
}

func TestAddMissingStartsInListDirAndForgets(t *testing.T) {
	isolate(t)
	eng := newFakeEngine()
	c, _, _ := newTest(t, eng)
	w, parent, dir := archiveList(t, c)
	setItem(t, w, nosfID, "Nosferatu", []iaFile{{Name: "film.mp4", Source: "original", Height: "720", Length: "3000", Size: "1048576000"}})
	if _, err := c.ImportList(context.Background(), muetsList, parent, nil); err != nil {
		t.Fatal(err)
	}
	id := muetsList + "/nosferatu"

	if _, err := c.AddMissing("https://letterboxd.com/u/list/autre//nosferatu", "ia:"+nosfID); err == nil {
		t.Fatal("film inconnu ajouté")
	}
	// The .torrent cannot be read yet: the film stays in « Non téléchargés ».
	if _, err := c.AddMissing(id, "ia:"+nosfID); err == nil {
		t.Fatal("ajout sans .torrent réussi")
	}
	onlyMissing(t)

	_, h := iaTorrent(t, w, nosfID, []tfile{{[]string{"film.mp4"}, 1000 * mb}, {[]string{nosfID + "_meta.xml"}, 2048}})
	j, err := c.AddMissing(id, "ia:"+nosfID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Hash != h {
		t.Fatalf("job = %+v", j)
	}
	if got := job(t, h); got.OutDir != dir {
		t.Fatalf("OutDir = %q, attendu %q", got.OutDir, dir)
	}
	if s, _ := lists.Load(); len(s.Missing) != 0 {
		t.Fatalf("non téléchargés = %+v", s.Missing)
	}
}
