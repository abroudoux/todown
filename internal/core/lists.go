package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/engine"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/yts"
)

// Letterboxd lists: a list link downloads all its films at once into
// <parent>/<list name>/. Films already there are skipped, the ones that
// cannot be downloaded are kept aside (Missing). Importing the same list
// again retries them.

// listDir is the folder of a list's films: <parent>/<list name>.
func listDir(parent, name string) string { return filepath.Join(parent, sanitize(name)) }

// listParent is where a list goes: the given folder, else where it was last
// imported, else the films folder.
func (c *Core) listParent(u, parent string) (string, error) {
	if parent != "" {
		return config.ResolveDir(parent)
	}
	if s, err := lists.Load(); err == nil && s.Parents[u] != "" {
		return s.Parents[u], nil
	}
	return c.filmsDir(), nil
}

// listSkipped returns the films (slugs) to leave out of the list u: skip
// when given (nil = not given), else those left out of its last import.
func listSkipped(u string, skip []string) []string {
	if skip != nil {
		return skip
	}
	if s, err := lists.Load(); err == nil {
		return s.Skipped[u]
	}
	return nil
}

func toSet(slugs []string) map[string]bool {
	set := make(map[string]bool, len(slugs))
	for _, s := range slugs {
		set[s] = true
	}
	return set
}

// candidate is a list film ready to be downloaded: a release t of movie on
// YTS, or an item of Internet Archive that surely is the film.
type candidate struct {
	item  letterboxd.ListItem
	film  letterboxd.Film
	movie *yts.Movie
	t     *yts.Torrent
	name  string

	archive     string // ArchivePrefix + item identifier ("": YTS)
	archiveSize int64  // size of the item's videos
}

// size is what the candidate will take on the disk, raw and as a mkv.
func (cd candidate) size() int64 {
	if cd.archive != "" {
		return cd.archiveSize
	}
	return cd.t.SizeBytes
}

// quality is shown when the candidate is started.
func (cd candidate) quality() string {
	if cd.archive != "" {
		return "Internet Archive"
	}
	return cd.t.Quality
}

// archiveProposed is the reason of a list film found on Internet Archive by
// its title only: the user checks it from « Non téléchargés ».
const archiveProposed = "Trouvé sur Internet Archive, à vérifier"

// found is what was found for one list film.
type found struct {
	item    letterboxd.ListItem
	name    string
	present bool       // already downloaded or being downloaded
	reason  string     // why it cannot be downloaded
	archive string     // with reason: the Internet Archive item to check
	cand    *candidate // ready to download
}

// lookupWorkers is how many films are looked up at once on Letterboxd and
// YTS: fast enough, without hammering the sites.
const lookupWorkers = 4

// lookupAll looks the films up concurrently and returns the results in the
// order of the list.
func (c *Core) lookupAll(ctx context.Context, api *yts.Client, items []letterboxd.ListItem, dir string) []found {
	out := make([]found, len(items))
	sem := make(chan struct{}, lookupWorkers)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if ctx.Err() != nil {
				return // stopping: the caller drops the results
			}
			out[i] = c.lookupFilm(ctx, api, it, dir)
		}()
	}
	wg.Wait()
	return out
}

func (c *Core) lookupFilm(ctx context.Context, api *yts.Client, it letterboxd.ListItem, dir string) found {
	l := found{item: it, name: it.Name}
	film, err := letterboxd.Fetch(c.HTTP, it.URL())
	if err != nil {
		l.reason = "page Letterboxd illisible: " + firstLine(err)
		return l
	}
	l.name = film.String()
	if alreadyHave(film.IMDbID, film.String(), dir, c.filmsDir()) {
		l.present = true
		return l
	}
	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if errors.Is(err, yts.ErrNotFound) {
		return c.lookupArchive(ctx, l, film, "pas sur YTS")
	}
	if err != nil {
		l.reason = firstLine(err)
		return l
	}
	cand := candidate{item: it, film: film, movie: movie, name: filmLabel(movie.Title, movie.Year)}
	imdb := movie.IMDbCode
	if imdb == "" {
		imdb = film.IMDbID
	}
	l.name = cand.name
	if alreadyHave(imdb, cand.name, dir, c.filmsDir()) {
		l.present = true
		return l
	}
	if cand.t, err = yts.Pick(movie.Torrents, "best"); err != nil {
		return c.lookupArchive(ctx, l, film, "aucun torrent sur YTS")
	}
	l.cand = &cand
	return l
}

// lookupArchive searches Internet Archive for a list film YTS has no
// torrent of (at most archiveBudget): an item that surely is the film is
// downloaded like the others, the best item found by its title only goes to
// « Non téléchargés » to be checked. Nothing found: the film is missing for
// reason.
func (c *Core) lookupArchive(parent context.Context, l found, film letterboxd.Film, reason string) found {
	ctx, cancel := context.WithTimeout(parent, archiveBudget)
	defer cancel()
	cds, err := archive.Find(ctx, c.HTTP, wantOf(film))
	if err != nil && parent.Err() == nil { // not when the import stops
		c.logf("%s: recherche sur archive.org : %v", l.name, err)
	}
	for _, cd := range cds {
		if cd.Sure {
			l.cand = &candidate{item: l.item, film: film, name: l.name, archive: ArchivePrefix + cd.Item.ID, archiveSize: cd.Size}
			return l
		}
	}
	if len(cds) > 0 {
		l.reason, l.archive = archiveProposed, ArchivePrefix+cds[0].Item.ID
		return l
	}
	l.reason = reason
	return l
}

// ImportList downloads every film of a list that is not there yet into
// <parent>/<list name> (parent "" = where the list was last imported, else
// the films folder). Films that cannot be downloaded are recorded as
// missing; the report is saved for the app and notified.
//
// skip leaves films (slugs) out, and is remembered for the list: nil leaves
// out the same films as its last import.
//
// ctx stops it between films (the host is stopping): the films already
// started stay queued, and the previous missing films of the list are kept.
func (c *Core) ImportList(ctx context.Context, link, parent string, skip []string) (lists.Report, error) {
	u, err := letterboxd.NormalizeListURL(link)
	if err != nil {
		return lists.Report{}, err
	}
	if parent, err = c.listParent(u, parent); err != nil {
		return lists.Report{}, err
	}
	release, err := lists.LockImport()
	if err != nil {
		return lists.Report{}, err
	}
	defer release()

	lb, err := letterboxd.FetchList(c.HTTP, u)
	if err == nil && len(lb.Items) == 0 {
		err = errors.New("liste vide ou privée (seules les listes publiques sont lisibles)")
	}
	skip = listSkipped(u, skip)
	skipped := toSet(skip)
	var items []letterboxd.ListItem
	for _, it := range lb.Items {
		if !skipped[it.Slug] {
			items = append(items, it)
		}
	}
	if err == nil && len(items) == 0 {
		return lists.Report{}, errors.New("aucun film de la liste n'est choisi")
	}
	r := lists.Report{List: lb.Name, Dir: listDir(parent, lb.Name), When: time.Now()}
	if err != nil {
		r.List, r.Error = u, err.Error()
		saveReport(r, u, nil)
		return r, err
	}
	_ = lists.Update(func(s *lists.Store) error {
		s.Importing = lb.Name
		if s.Parents == nil {
			s.Parents = map[string]string{}
		}
		s.Parents[u] = parent
		if len(skip) == 0 {
			delete(s.Skipped, u)
		} else {
			if s.Skipped == nil {
				s.Skipped = map[string][]string{}
			}
			s.Skipped[u] = skip
		}
		return nil
	})
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return r, err
	}
	if n := len(lb.Items) - len(items); n > 0 {
		c.logf("→ %s: %d films (%d laissés de côté) → %s", lb.Name, len(items), n, r.Dir)
	} else {
		c.logf("→ %s: %d films → %s", lb.Name, len(items), r.Dir)
	}

	// 1. Look every film up first (in parallel), so the disk check sees the
	// whole list.
	api := yts.New(c.HTTP)
	var todo []candidate
	var missing []lists.Missing
	miss := func(it letterboxd.ListItem, name, reason, ia string) {
		missing = append(missing, lists.Missing{Slug: it.Slug, Name: name, List: lb.Name, URL: u, Reason: reason, When: time.Now(),
			Film: it.URL(), Dir: r.Dir, Archive: ia})
		c.logf("  · %s: %s", name, reason)
	}
	looked := c.lookupAll(ctx, api, items, r.Dir)
	if err := ctx.Err(); err != nil {
		return r, interrupted(err)
	}
	for _, res := range looked {
		switch {
		case res.present:
			r.Present++
			c.logf("  = %s déjà là", res.name)
		case res.reason != "":
			miss(res.item, res.name, res.reason, res.archive)
		default:
			todo = append(todo, *res.cand)
		}
	}

	// 2. Start the downloads that fit on the destination disk (the raw files
	// and the mkv both go there): all of them at once, plus one mkv being
	// written at a time, while keeping minFree free.
	free := paths.FreeBytes(r.Dir)
	left, mkv := c.committedOn(r.Dir)
	for _, cand := range todo {
		if err := ctx.Err(); err != nil {
			return r, interrupted(err)
		}
		size := cand.size()
		need := left + size + max(mkv, size)
		if free >= 0 && free-need < c.minFree {
			miss(cand.item, cand.name, fmt.Sprintf("pas assez de place sur le disque de destination (%d Go libres)", free>>30), "")
			continue
		}
		var err error
		if id, ok := strings.CutPrefix(cand.archive, ArchivePrefix); ok {
			var j APIJob
			if j, err = c.startArchiveCtx(ctx, cand.film, id, r.Dir); err == nil {
				// What the torrent's videos really take: archive.org may
				// give no sizes.
				size = jobOf(j.Hash).Size
			}
		} else {
			_, err = c.Start(api, &cand.film, cand.movie, cand.t, r.Dir)
		}
		if err != nil {
			if ctx.Err() != nil {
				return r, interrupted(ctx.Err())
			}
			miss(cand.item, cand.name, firstLine(err), "")
			continue
		}
		left += size
		mkv = max(mkv, size)
		r.Started++
		c.logf("  ▶ %s · %s", cand.name, cand.quality())
	}
	r.Missing = len(missing)

	saveReport(r, u, missing)
	c.Notify("todown: "+lb.Name, fmt.Sprintf("%d film(s) lancé(s), %d déjà là, %d introuvable(s)", r.Started, r.Present, r.Missing))
	return r, nil
}

// interrupted ends an import stopped by its context: it is no longer
// running, and nothing else of the list's record changes.
func interrupted(err error) error {
	_ = lists.Update(func(s *lists.Store) error { s.Importing = ""; return nil })
	return fmt.Errorf("import interrompu: %w", err)
}

// saveReport records the outcome of an import of the list u and replaces
// its missing films with the new ones.
func saveReport(r lists.Report, u string, missing []lists.Missing) {
	_ = lists.Update(func(s *lists.Store) error {
		kept := s.Missing[:0]
		for _, m := range s.Missing {
			if m.URL != u {
				kept = append(kept, m)
			}
		}
		s.Missing = append(kept, missing...)
		s.Importing, s.Last = "", &r
		return nil
	})
}

// Missing is the running import, the last one, and the list films that
// could not be downloaded.
func (c *Core) Missing() (APIMissingReport, error) {
	s, err := lists.Load()
	if err != nil {
		return APIMissingReport{}, err
	}
	return APIMissingReport{Importing: s.Importing, Last: s.Last, Missing: s.Missing}, nil
}

// RemoveMissing forgets films not downloaded; an id is the list link + "/"
// + the film's slug.
func (c *Core) RemoveMissing(ids ...string) error {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	return lists.Update(func(s *lists.Store) error {
		kept := s.Missing[:0]
		for _, m := range s.Missing {
			if !want[m.URL+"/"+m.Slug] {
				kept = append(kept, m)
			}
		}
		s.Missing = kept
		return nil
	})
}

// AddMissing downloads a film of « Non téléchargés » (id: the list link +
// "/" + its slug) with the version hash, into its list folder, and forgets
// it. A failure keeps it there.
func (c *Core) AddMissing(id, hash string) (APIJob, error) {
	s, err := lists.Load()
	if err != nil {
		return APIJob{}, err
	}
	var m *lists.Missing
	for i := range s.Missing {
		if s.Missing[i].URL+"/"+s.Missing[i].Slug == id {
			m = &s.Missing[i]
			break
		}
	}
	if m == nil {
		return APIJob{}, errors.New("ce film n'est plus dans « Non téléchargés »")
	}
	film := m.Film
	if film == "" { // recorded before the link was kept
		film = letterboxd.ListItem{Slug: m.Slug}.URL()
	}
	j, err := c.AddTo(film, hash, m.Dir)
	if err != nil {
		return APIJob{}, err
	}
	if err := c.RemoveMissing(id); err != nil {
		c.logf("%s: retrait de « Non téléchargés » : %v", m.Name, err)
	}
	return j, nil
}

// ClearMissing forgets every film not downloaded.
func (c *Core) ClearMissing() error {
	return lists.Update(func(s *lists.Store) error { s.Missing = nil; return nil })
}

// alreadyHave reports whether the film is being downloaded by todown or its
// mkv exists in one of dirs.
func alreadyHave(imdb, name string, dirs ...string) bool {
	for _, d := range dirs {
		if filmIn(d, name) {
			return true
		}
	}
	list, _ := jobs.List()
	for _, j := range list {
		if (imdb == "" || !strings.EqualFold(j.IMDbID, imdb)) && j.Name() != name {
			continue
		}
		if j.State == jobs.Pending || j.State == jobs.Running {
			return true
		}
		if _, err := os.Stat(j.Output); j.State == jobs.Done && err == nil {
			return true
		}
	}
	return false
}

// filmIn reports whether dir holds the film "Title (Year)" in any of the
// layouts todown has used: "(Year) Title - 1h57.mkv" directly in dir (current),
// "(Year) Title - 1h57/Title (Year).mkv", or "Title (Year)/Title (Year).mkv".
func filmIn(dir, name string) bool {
	mkv := sanitize(name) + ".mkv"
	if _, err := os.Stat(filepath.Join(dir, sanitize(name), mkv)); err == nil {
		return true
	}
	m := titleYearRe.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	prefix := sanitize(fmt.Sprintf("(%s) %s", m[2], strings.TrimSpace(m[1])))
	// rest of the name after the prefix: nothing, or " - <length>"
	matches := func(n string) bool {
		rest, ok := strings.CutPrefix(n, prefix)
		return ok && (rest == "" || strings.HasPrefix(rest, " - "))
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := e.Name()
		switch {
		case !e.IsDir() && strings.HasSuffix(n, ".mkv") && matches(strings.TrimSuffix(n, ".mkv")):
			return true
		case e.IsDir() && matches(n):
			if _, err := os.Stat(filepath.Join(dir, n, mkv)); err == nil {
				return true
			}
		}
	}
	return false
}

// committedOn is the space that the films todown is still processing will
// take on the disk of dir: what is left to download there, and the biggest
// mkv to be written there (mkvs are made one at a time, and the raw files are
// removed after each). A film the engine does not know (yet), or every film
// when this Core is not the host, counts as not downloaded at all.
func (c *Core) committedOn(dir string) (left, mkv int64) {
	list, err := jobs.List()
	if err != nil {
		return 0, 0
	}
	known := map[string]engine.Torrent{}
	if c.eng != nil {
		if torrents, err := c.eng.List(); err == nil {
			for _, t := range torrents {
				known[strings.ToLower(t.Hash)] = t
			}
		}
	}
	for _, j := range list {
		if j.State != jobs.Pending && j.State != jobs.Running {
			continue
		}
		todo, size := j.Size, j.Size
		dl := j.DownloadDir
		if t, ok := known[strings.ToLower(j.Hash)]; ok {
			todo, size = t.Left, t.Size
			if dl == "" {
				dl = filepath.Dir(t.Path)
			}
		}
		if dl != "" && paths.SameDisk(dl, dir) {
			left += todo
		}
		if paths.SameDisk(j.OutDir, dir) {
			mkv = max(mkv, size)
		}
	}
	return left, mkv
}
