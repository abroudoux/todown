package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/yts"
)

// Letterboxd lists: a list link downloads all its films at once into
// ~/films/<list name>/<Title (Year)>/. Films already there are skipped, the
// ones that cannot be downloaded are kept aside (todown list). Importing the
// same list again retries them. The CLI and the app (todown json …) share
// the functions below.

const listUsage = `Usage:
  todown list [-o dossier] <lien-de-liste>
                                télécharge d'un coup tous les films d'une liste ou watchlist
                                Letterboxd dans <dossier>/<nom de la liste>/ (défaut: le
                                dossier des films, ou celui du dernier import de la liste)
  todown list                   films de listes qui n'ont pas pu être téléchargés
  todown list clear             vide cette liste de films introuvables

Les films déjà présents sont ignorés: réimporter une liste retente ceux qui manquaient.
`

const (
	listQuality = "1080p" // repli sur la meilleure qualité dispo
	listMinFree = 10 << 30
)

func listCmd(args []string) int {
	switch {
	case len(args) == 0:
		return listShow()
	case len(args) == 1 && args[0] == "clear":
		if err := lists.Update(func(s *lists.Store) error { s.Missing = nil; return nil }); err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		fmt.Printf("%s liste des films introuvables vidée\n", okStyle.Render("✓"))
		return 0
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"), len(args) == 3 && args[0] == "-o":
		parent, link := "", args[0]
		if len(args) == 3 {
			parent, link = args[1], args[2]
		}
		r, err := importList(link, parent, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		fmt.Printf("%s %s: %d lancé(s), %d déjà là, %d introuvable(s) → %s\n",
			okStyle.Render("✓"), r.List, r.Started, r.Present, r.Missing, r.Dir)
		if r.Missing > 0 {
			fmt.Println(dimStyle.Render("  todown list pour voir les films introuvables"))
		}
		return 0
	}
	fmt.Fprint(os.Stderr, listUsage)
	return 2
}

// listDir is the folder of a list's films: <parent>/<list name>.
func listDir(parent, name string) string { return filepath.Join(parent, sanitize(name)) }

// listParent is where a list goes: the given folder, else where it was last
// imported, else the default films folder.
func listParent(u, parent string) (string, error) {
	if parent != "" {
		return config.ResolveDir(parent)
	}
	if s, err := lists.Load(); err == nil && s.Parents[u] != "" {
		return s.Parents[u], nil
	}
	return defaultOutDir(), nil
}

// startImport imports a list in the background (the app does not wait).
// parent is optional (see listParent).
func startImport(link, parent string) error {
	if _, err := letterboxd.NormalizeListURL(link); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(jobs.Dir(), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(jobs.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()
	args := []string{"list", link}
	if parent != "" {
		args = []string{"list", "-o", parent, link}
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// candidate is a list film found on YTS, ready to be downloaded.
type candidate struct {
	item  letterboxd.ListItem
	movie *yts.Movie
	t     *yts.Torrent
	imdb  string
	name  string
}

// found is what was found for one list film.
type found struct {
	item    letterboxd.ListItem
	name    string
	present bool       // already downloaded or being downloaded
	reason  string     // why it cannot be downloaded
	cand    *candidate // ready to download
}

// lookupWorkers is how many films are looked up at once on Letterboxd and
// YTS: fast enough, without hammering the sites.
const lookupWorkers = 4

// lookupAll looks the films up concurrently and returns the results in the
// order of the list.
func lookupAll(client *http.Client, api *yts.Client, items []letterboxd.ListItem, dir string) []found {
	out := make([]found, len(items))
	sem := make(chan struct{}, lookupWorkers)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i] = lookupFilm(client, api, it, dir)
		}()
	}
	wg.Wait()
	return out
}

func lookupFilm(client *http.Client, api *yts.Client, it letterboxd.ListItem, dir string) found {
	l := found{item: it, name: it.Name}
	film, err := letterboxd.Fetch(client, it.URL())
	if err != nil {
		l.reason = "page Letterboxd illisible: " + firstLine(err)
		return l
	}
	l.name = film.String()
	if alreadyHave(film.IMDbID, film.String(), dir, defaultOutDir()) {
		l.present = true
		return l
	}
	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if errors.Is(err, yts.ErrNotFound) {
		l.reason = "pas sur YTS"
		return l
	}
	if err != nil {
		l.reason = firstLine(err)
		return l
	}
	c := candidate{item: it, movie: movie, imdb: movie.IMDbCode, name: jobs.Job{Title: movie.Title, Year: movie.Year}.Name()}
	if c.imdb == "" {
		c.imdb = film.IMDbID
	}
	l.name = c.name
	if alreadyHave(c.imdb, c.name, dir, defaultOutDir()) {
		l.present = true
		return l
	}
	if c.t, err = yts.Pick(movie.Torrents, listQuality); err != nil {
		c.t, err = yts.Pick(movie.Torrents, "best")
	}
	if err != nil {
		l.reason = "aucun torrent sur YTS"
		return l
	}
	l.cand = &c
	return l
}

// importList downloads every film of a list that is not there yet. Films
// that cannot be downloaded are recorded as missing; the report is saved
// for the app and notified.
func importList(link, parent string, verbose bool) (lists.Report, error) {
	say := func(format string, args ...any) {
		if verbose {
			fmt.Printf(format+"\n", args...)
		}
	}
	u, err := letterboxd.NormalizeListURL(link)
	if err != nil {
		return lists.Report{}, err
	}
	if parent, err = listParent(u, parent); err != nil {
		return lists.Report{}, err
	}
	release, err := lists.LockImport()
	if err != nil {
		return lists.Report{}, err
	}
	defer release()

	client := &http.Client{Timeout: 30 * time.Second}
	lb, err := letterboxd.FetchList(client, u)
	if err == nil && len(lb.Items) == 0 {
		err = errors.New("liste vide ou privée (seules les listes publiques sont lisibles)")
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
		return nil
	})
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return r, err
	}
	say("→ %s: %d films → %s", lb.Name, len(lb.Items), r.Dir)

	// 1. Look every film up first (in parallel), so the disk check sees the
	// whole list.
	api := yts.New(client)
	var todo []candidate
	var missing []lists.Missing
	miss := func(it letterboxd.ListItem, name, reason string) {
		missing = append(missing, lists.Missing{Slug: it.Slug, Name: name, List: lb.Name, URL: u, Reason: reason, When: time.Now()})
		say("  · %s: %s", name, reason)
	}
	for _, res := range lookupAll(client, api, lb.Items, r.Dir) {
		switch {
		case res.present:
			r.Present++
			say("  = %s déjà là", res.name)
		case res.reason != "":
			miss(res.item, res.name, res.reason)
		default:
			todo = append(todo, *res.cand)
		}
	}

	// 2. Start the downloads that fit on the destination disk (the raw files
	// and the mkv both go there): all of them at once, plus one mkv being
	// written at a time, while keeping listMinFree free.
	tr := newTransmission()
	free := freeBytes(r.Dir)
	left, mkv := committedOn(r.Dir)
	for _, c := range todo {
		need := left + c.t.SizeBytes + max(mkv, c.t.SizeBytes)
		if free >= 0 && free-need < listMinFree {
			miss(c.item, c.name, fmt.Sprintf("pas assez de place sur le disque de destination (%d Go libres)", free>>30))
			continue
		}
		res, err := addTorrent(tr, api, c.movie, c.t, filepath.Dir(r.Dir))
		if err != nil {
			miss(c.item, c.name, firstLine(err))
			continue
		}
		hash := res.Hash
		if hash == "" {
			hash = strings.ToLower(c.t.Hash)
		}
		_ = tr.SetSeeding(hash, false, defaultUploadKBps)
		if err := jobs.Add(jobs.Job{Hash: hash, Title: c.movie.Title, Year: c.movie.Year, IMDbID: c.imdb, OutDir: r.Dir}); err != nil {
			miss(c.item, c.name, firstLine(err))
			continue
		}
		left += c.t.SizeBytes
		mkv = max(mkv, c.t.SizeBytes)
		r.Started++
		say("  ▶ %s · %s", c.name, c.t.Quality)
	}
	r.Missing = len(missing)

	if r.Started > 0 {
		if err := startWatcher(); err != nil {
			say("  ✗ suivi en arrière-plan: %v", err)
		}
	}
	saveReport(r, u, missing)
	notify("todown: "+lb.Name, fmt.Sprintf("%d film(s) lancé(s), %d déjà là, %d introuvable(s)", r.Started, r.Present, r.Missing))
	return r, nil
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

func listShow() int {
	s, err := lists.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	if s.Importing != "" {
		fmt.Printf("%s import de %s en cours\n", okStyle.Render("●"), s.Importing)
	}
	if len(s.Missing) == 0 {
		fmt.Println("aucun film introuvable · todown list <lien-de-liste> pour télécharger une liste")
		return 0
	}
	list := ""
	for _, m := range s.Missing {
		if m.List != list {
			list = m.List
			fmt.Printf("%s %s %s\n", warnStyle.Render("●"), list, dimStyle.Render(m.URL))
		}
		fmt.Printf("  %s %s\n", m.Name, dimStyle.Render("· "+m.Reason))
	}
	fmt.Println(dimStyle.Render("réimporte une liste pour retenter ses films · todown list clear pour vider"))
	return 0
}

// alreadyHave reports whether the film is being downloaded by todown or its
// mkv exists in one of dirs.
func alreadyHave(imdb, name string, dirs ...string) bool {
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, sanitize(name), sanitize(name)+".mkv")); err == nil {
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

// committedOn is the space that the films todown is still processing will
// take on the disk of dir: what is left to download there, and the biggest
// mkv to be written there (mkvs are made one at a time, and the raw files are
// removed after each).
func committedOn(dir string) (left, mkv int64) {
	list, err := jobs.List()
	if err != nil {
		return 0, 0
	}
	pending := map[string]jobs.Job{}
	for _, j := range list {
		if j.State == jobs.Pending || j.State == jobs.Running {
			pending[strings.ToLower(j.Hash)] = j
		}
	}
	if len(pending) == 0 {
		return 0, 0
	}
	torrents, err := newTransmission().List()
	if err != nil {
		return 0, 0
	}
	for _, t := range torrents {
		j, ok := pending[strings.ToLower(t.Hash)]
		if !ok {
			continue
		}
		if sameDisk(t.DownloadDir, dir) {
			left += t.Left
		}
		if sameDisk(j.OutDir, dir) {
			mkv = max(mkv, t.Size)
		}
	}
	return left, mkv
}

// freeBytes is the free space of dir, or -1 if unknown.
func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
