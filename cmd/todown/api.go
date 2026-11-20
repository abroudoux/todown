package main

// Machine-readable interface used by the macOS app:
//
//	todown json resolve <lien-letterboxd>        film + torrents disponibles
//	todown json add <lien-letterboxd> <hash>     télécharge, envoie à Transmission, met en file
//	todown json status                           file + avancement en direct
//	todown json remove <hash>                    retire un film de la liste todown
//	todown json pause|resume <hash>              pause / reprise dans Transmission
//	todown json delete <hash> [data]             supprime de Transmission (+ fichiers si "data")
//
// Every command prints one JSON object on stdout. On failure it prints
// {"error": "..."} and exits with status 1.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/lists"
	"github.com/abroudoux/todown/internal/transmission"
	"github.com/abroudoux/todown/internal/yts"
)

type apiTorrent struct {
	Hash    string `json:"hash"`
	Quality string `json:"quality"`
	Type    string `json:"type"`
	Codec   string `json:"codec"`
	Size    string `json:"size"`
	Seeds   int    `json:"seeds"`
	Peers   int    `json:"peers"`
}

type apiFilm struct {
	Title    string       `json:"title"`
	Year     int          `json:"year"`
	IMDbID   string       `json:"imdb_id"`
	Cover    string       `json:"cover,omitempty"`
	Torrents []apiTorrent `json:"torrents"`
	Default  string       `json:"default"` // hash of the version picked by default: the best quality
}

type apiJob struct {
	Hash  string `json:"hash"`
	Name  string `json:"name"`
	State string `json:"state"` // pending, processing, done, failed
}

// apiDownload is one row of the app: a Transmission torrent, a todown job, or both.
type apiDownload struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	State    string  `json:"state"` // downloading, seeding, paused, checking, queued, error, finished, removed
	Progress float64 `json:"progress"`
	Size     int64   `json:"size"`
	Left     int64   `json:"left"`
	Down     int64   `json:"down"`
	Up       int64   `json:"up"`
	ETA      int64   `json:"eta"`
	Peers    int     `json:"peers"`
	Seeders  int     `json:"seeders"`
	Ratio    float64 `json:"ratio"`
	Error    string  `json:"error,omitempty"`
	Path     string  `json:"path,omitempty"`
	Added    int64   `json:"added"`

	// todown post-processing (nil when the torrent was not added by todown).
	Job *apiJobInfo `json:"job,omitempty"`
}

type apiJobInfo struct {
	State  string `json:"state"` // pending, processing, done, failed
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type apiStatus struct {
	Downloads      []apiDownload `json:"downloads"`
	Down           int64         `json:"down"`
	Up             int64         `json:"up"`
	Transmission   bool          `json:"transmission"`
	Watcher        bool          `json:"watcher"`
	Agent          bool          `json:"agent"`
	OutDir         string        `json:"out_dir"`
	SubtitlesReady bool          `json:"subtitles_ready"`
	Paused         bool          `json:"paused"`         // every download paused by the user
	CanPauseAll    bool          `json:"can_pause_all"`  // something is downloading
	CanResumeAll   bool          `json:"can_resume_all"` // something unfinished is paused
	// AllAction is the action of the global button: pause, resume, or ""
	// when there is nothing to pause or resume.
	AllAction string `json:"all_action"`
}

func jsonCmd(args []string) int {
	if len(args) == 0 {
		return jsonFail(errors.New("usage: todown json resolve|add|status|remove"))
	}
	var (
		out any
		err error
	)
	switch args[0] {
	case "resolve":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json resolve <lien>"))
		}
		out, err = apiOpen(args[1])
	case "add":
		if len(args) != 3 && !(len(args) == 4 && args[3] == "seed") {
			return jsonFail(errors.New("usage: todown json add <lien> <hash> [seed]"))
		}
		out, err = apiAdd(args[1], args[2], len(args) == 4)
	case "status":
		out, err = apiStatusNow()
	case "pause-all":
		err = pauseAll(true)
		out = map[string]bool{"ok": err == nil}
	case "resume-all":
		err = pauseAll(false)
		out = map[string]bool{"ok": err == nil}
	case "list-import":
		// Downloads every film of a list, in the background.
		// todown json list-import <lien> [dossier-parent]
		if len(args) != 2 && len(args) != 3 {
			return jsonFail(errors.New("usage: todown json list-import <lien-de-liste> [dossier]"))
		}
		parent := ""
		if len(args) == 3 {
			parent = args[2]
		}
		err = startImport(args[1], parent)
		out = map[string]bool{"ok": err == nil}
	case "films-dir":
		// todown json films-dir [dossier]: get or set the default folder
		if len(args) == 2 {
			err = config.SetFilmsDir(args[1])
		}
		out = map[string]string{"films_dir": defaultOutDir()}
	case "missing":
		out, err = apiMissing()
	case "missing-clear":
		err = lists.Update(func(s *lists.Store) error { s.Missing = nil; return nil })
		out = map[string]bool{"ok": err == nil}
	case "remove":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json remove <hash>"))
		}
		out, err = apiRemove(args[1])
	case "pause", "resume":
		if len(args) != 2 {
			return jsonFail(fmt.Errorf("usage: todown json %s <hash>", args[0]))
		}
		tr := newTransmission()
		if args[0] == "pause" {
			err = tr.Stop(args[1])
		} else {
			err = tr.Start(args[1])
		}
		out = map[string]bool{"ok": err == nil}
	case "delete":
		// todown json delete <hash> [data]
		if len(args) < 2 || len(args) > 3 {
			return jsonFail(errors.New("usage: todown json delete <hash> [data]"))
		}
		withData := len(args) == 3 && args[2] == "data"
		err = newTransmission().Remove(args[1], withData)
		if err == nil {
			_, err = apiRemove(args[1])
		}
		out = map[string]bool{"ok": err == nil}
	default:
		err = fmt.Errorf("commande inconnue: %s", args[0])
	}
	if err != nil {
		return jsonFail(err)
	}
	json.NewEncoder(os.Stdout).Encode(out)
	return 0
}

func jsonFail(err error) int {
	json.NewEncoder(os.Stdout).Encode(map[string]string{"error": firstLine(err)})
	return 1
}

func lookup(link string) (*letterboxd.Film, *yts.Movie, *yts.Client, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	film, err := letterboxd.Fetch(client, strings.TrimSpace(link))
	if err != nil {
		return nil, nil, nil, err
	}
	api := yts.New(client)
	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if err != nil {
		return &film, nil, nil, err
	}
	return &film, movie, api, nil
}

// apiResolved is what a pasted link points to: a film to pick a torrent for,
// or a list to follow.
type apiResolved struct {
	Kind string        `json:"kind"` // film or list
	Film *apiFilm      `json:"film,omitempty"`
	List *apiListShort `json:"list,omitempty"`
}

type apiListShort struct {
	URL    string `json:"url"`
	Name   string `json:"name"`
	Folder string `json:"folder"` // name of the list's folder, created in Parent
	Parent string `json:"parent"` // default location: last one used for this list, else the films folder
	Dir    string `json:"dir"`
	Count  int    `json:"count"`
}

func apiOpen(link string) (apiResolved, error) {
	if u, err := letterboxd.NormalizeListURL(link); err == nil {
		lb, err := letterboxd.FetchList(&http.Client{Timeout: 30 * time.Second}, u)
		if err != nil {
			return apiResolved{}, err
		}
		if len(lb.Items) == 0 {
			return apiResolved{}, errors.New("liste vide ou privée (seules les listes publiques sont lisibles)")
		}
		parent, _ := listParent(u, "")
		return apiResolved{Kind: "list", List: &apiListShort{URL: u, Name: lb.Name, Folder: sanitize(lb.Name),
			Parent: parent, Dir: listDir(parent, lb.Name), Count: len(lb.Items)}}, nil
	}
	f, err := apiResolve(link)
	if err != nil {
		return apiResolved{}, err
	}
	return apiResolved{Kind: "film", Film: &f}, nil
}

// apiMissingReport: the running import, the last one, and the list films
// that could not be downloaded.
type apiMissingReport struct {
	Importing string          `json:"importing"` // list name, "" if none
	Last      *lists.Report   `json:"last"`
	Missing   []lists.Missing `json:"missing"`
}

func apiMissing() (apiMissingReport, error) {
	s, err := lists.Load()
	if err != nil {
		return apiMissingReport{}, err
	}
	return apiMissingReport{Importing: s.Importing, Last: s.Last, Missing: s.Missing}, nil
}

func apiResolve(link string) (apiFilm, error) {
	film, movie, _, err := lookup(link)
	if err != nil {
		return apiFilm{}, err
	}
	// The Letterboxd poster first: YTS images are on a domain French ISPs block.
	cover := film.Poster
	if cover == "" {
		cover = movie.Cover
	}
	f := apiFilm{Title: movie.Title, Year: movie.Year, IMDbID: movie.IMDbCode, Cover: cover}
	if f.IMDbID == "" {
		f.IMDbID = film.IMDbID
	}
	if best, err := yts.Pick(movie.Torrents, "best"); err == nil {
		f.Default = strings.ToLower(best.Hash)
	}
	for _, t := range movie.Torrents {
		f.Torrents = append(f.Torrents, apiTorrent{
			Hash: strings.ToLower(t.Hash), Quality: t.Quality, Type: t.Type, Codec: t.Codec,
			Size: t.Size, Seeds: t.Seeds, Peers: t.Peers,
		})
	}
	return f, nil
}

func apiAdd(link, hash string, seed bool) (apiJob, error) {
	film, movie, api, err := lookup(link)
	if err != nil {
		return apiJob{}, err
	}
	var t *yts.Torrent
	for i := range movie.Torrents {
		if strings.EqualFold(movie.Torrents[i].Hash, hash) {
			t = &movie.Torrents[i]
		}
	}
	if t == nil {
		return apiJob{}, errors.New("torrent introuvable pour ce film")
	}

	outDir := defaultOutDir()
	tr := newTransmission()
	res, err := addTorrent(tr, api, movie, t, outDir)
	if err != nil {
		return apiJob{}, err
	}
	h := res.Hash
	if h == "" {
		h = strings.ToLower(t.Hash)
	}
	_ = tr.SetSeeding(h, seed, defaultUploadKBps) // non-fatal: the download runs anyway
	imdb := movie.IMDbCode
	if imdb == "" {
		imdb = film.IMDbID
	}
	j := jobs.Job{Hash: h, Title: movie.Title, Year: movie.Year, IMDbID: imdb, OutDir: outDir, Seed: seed}
	if err := jobs.Add(j); err != nil {
		return apiJob{}, err
	}
	if err := startWatcher(); err != nil {
		return apiJob{}, err
	}
	return apiJob{Hash: h, Name: j.Name(), State: "pending"}, nil
}

func apiStatusNow() (apiStatus, error) {
	list, err := jobs.List()
	if err != nil {
		return apiStatus{}, err
	}
	s := apiStatus{Downloads: []apiDownload{}, Agent: agentInstalled(), OutDir: defaultOutDir(), Paused: jobs.Paused()}
	s.SubtitlesReady = os.Getenv("OPENSUBTITLES_API_KEY") != "" || s.Agent
	if release, ok, err := jobs.TryLockWatcher(); err == nil {
		if ok {
			release()
		} else {
			s.Watcher = true
		}
	}

	byHash := map[string]jobs.Job{}
	for _, j := range list {
		byHash[strings.ToLower(j.Hash)] = j
	}

	tr := newTransmission()
	tr.HTTP.Timeout = 3 * time.Second
	torrents, err := tr.List()
	s.Transmission = err == nil
	seen := map[string]bool{}

	sort.Slice(torrents, func(a, b int) bool { return torrents[a].AddedDate > torrents[b].AddedDate })
	for _, t := range torrents {
		h := strings.ToLower(t.Hash)
		seen[h] = true
		d := apiDownload{
			Hash: h, Name: t.Name, State: torrentState(t), Progress: t.PercentDone,
			Size: t.Size, Left: t.Left, Down: t.RateDown, Up: t.RateUp, ETA: t.ETA,
			Peers: t.PeersTotal, Seeders: t.Peers, Ratio: t.Ratio, Error: t.ErrorString,
			Path: t.Path(), Added: t.AddedDate,
		}
		if t.Error == 0 {
			d.Error = ""
		}
		if j, ok := byHash[h]; ok {
			d.Name = j.Name()
			d.Job = jobInfo(j)
		}
		s.Down += t.RateDown
		s.Up += t.RateUp
		if !t.Done() {
			if t.State == 0 {
				s.CanResumeAll = true
			} else {
				s.CanPauseAll = true
			}
		}
		s.Downloads = append(s.Downloads, d)
	}

	// todown jobs whose torrent is no longer in Transmission (or daemon offline).
	for i := len(list) - 1; i >= 0; i-- {
		j := list[i]
		h := strings.ToLower(j.Hash)
		if seen[h] {
			continue
		}
		d := apiDownload{Hash: h, Name: j.Name(), State: "removed", Added: j.Added.Unix(), Job: jobInfo(j)}
		if j.State == jobs.Done || j.State == jobs.Running {
			d.Progress = 1
		}
		s.Downloads = append(s.Downloads, d)
	}
	switch {
	case s.CanPauseAll:
		s.AllAction = "pause"
	case s.CanResumeAll || s.Paused:
		s.AllAction = "resume"
	}
	return s, nil
}

// pauseAll pauses (or resumes) every unfinished download and remembers it,
// so that list syncs do not start new ones while paused.
func pauseAll(pause bool) error {
	tr := newTransmission()
	list, err := tr.List()
	if err != nil {
		return err
	}
	var hashes []string
	for _, t := range list {
		if !t.Done() {
			hashes = append(hashes, t.Hash)
		}
	}
	if pause {
		err = tr.StopMany(hashes)
	} else {
		err = tr.StartMany(hashes)
	}
	if err != nil {
		return err
	}
	return jobs.SetPaused(pause)
}

func jobInfo(j jobs.Job) *apiJobInfo {
	info := &apiJobInfo{Output: j.Output, Error: j.Error}
	switch j.State {
	case jobs.Done:
		info.State = "done"
	case jobs.Failed:
		info.State = "failed"
	case jobs.Running:
		info.State = "processing"
	default:
		info.State = "pending"
	}
	return info
}

func torrentState(t transmission.Status) string {
	if t.Error == 3 {
		return "error"
	}
	switch t.State {
	case 0:
		if t.Done() {
			return "finished"
		}
		return "paused"
	case 1, 2:
		return "checking"
	case 3, 5:
		return "queued"
	case 6:
		return "seeding"
	}
	return "downloading"
}

func apiRemove(hash string) (map[string]bool, error) {
	hash = strings.ToLower(hash)
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		out := l[:0]
		for _, j := range l {
			if j.Hash != hash {
				out = append(out, j)
			}
		}
		return out, nil
	})
	return map[string]bool{"ok": err == nil}, err
}
