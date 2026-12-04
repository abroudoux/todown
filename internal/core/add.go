package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/yts"
)

// lookup finds the Letterboxd film and its YTS releases.
func (c *Core) lookup(link string) (*letterboxd.Film, *yts.Movie, *yts.Client, error) {
	film, err := letterboxd.Fetch(c.HTTP, strings.TrimSpace(link))
	if err != nil {
		return nil, nil, nil, err
	}
	api := yts.New(c.HTTP)
	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if err != nil {
		return &film, nil, nil, err
	}
	return &film, movie, api, nil
}

// Resolve tells what link points to: a film with its versions (the best
// quality picked by default), or a list.
func (c *Core) Resolve(link string) (APIResolved, error) {
	if u, err := letterboxd.NormalizeListURL(link); err == nil {
		lb, err := letterboxd.FetchList(c.HTTP, u)
		if err != nil {
			return APIResolved{}, err
		}
		if len(lb.Items) == 0 {
			return APIResolved{}, errors.New("liste vide ou privée (seules les listes publiques sont lisibles)")
		}
		parent, _ := c.listParent(u, "")
		skipped := toSet(listSkipped(u, nil))
		films := make([]APIListFilm, 0, len(lb.Items))
		for _, it := range lb.Items {
			films = append(films, APIListFilm{Slug: it.Slug, Name: it.Name, Skipped: skipped[it.Slug]})
		}
		return APIResolved{Kind: "list", List: &APIListShort{URL: u, Name: lb.Name, Folder: sanitize(lb.Name),
			Parent: parent, Dir: listDir(parent, lb.Name), Count: len(lb.Items), Films: films}}, nil
	}
	f, err := c.resolveFilm(link)
	if err != nil {
		return APIResolved{}, err
	}
	return APIResolved{Kind: "film", Film: &f}, nil
}

func (c *Core) resolveFilm(link string) (APIFilm, error) {
	film, movie, _, err := c.lookup(link)
	if err != nil && (film == nil || !errors.Is(err, yts.ErrNotFound)) {
		return APIFilm{}, err
	}
	if movie == nil || len(movie.Torrents) == 0 {
		// YTS has nothing: Internet Archive may have it.
		if vs := c.archiveVersions(*film); len(vs) > 0 {
			f := APIFilm{Title: film.Title, Year: film.Year, IMDbID: film.IMDbID, Cover: film.Poster, Torrents: vs}
			for _, v := range vs {
				if v.Sure {
					f.Default = v.Hash
					break
				}
			}
			return f, nil
		}
		if err != nil {
			return APIFilm{}, err
		}
	}
	// The Letterboxd poster first: YTS images are on a domain French ISPs block.
	cover := film.Poster
	if cover == "" {
		cover = movie.Cover
	}
	f := APIFilm{Title: movie.Title, Year: movie.Year, IMDbID: movie.IMDbCode, Cover: cover}
	if f.IMDbID == "" {
		f.IMDbID = film.IMDbID
	}
	if best, err := yts.Pick(movie.Torrents, "best"); err == nil {
		f.Default = strings.ToLower(best.Hash)
	}
	for _, t := range movie.Torrents {
		f.Torrents = append(f.Torrents, APITorrent{
			Hash: strings.ToLower(t.Hash), Quality: t.Quality, Type: t.Type, Codec: t.Codec,
			Size: t.Size, Seeds: t.Seeds, Peers: t.Peers, Origin: "yts",
		})
	}
	return f, nil
}

// Add downloads the version hash of the film at link into the films folder.
func (c *Core) Add(link, hash string) (APIJob, error) { return c.AddTo(link, hash, "") }

// AddTo is Add into outDir ("" = the films folder).
func (c *Core) AddTo(link, hash, outDir string) (APIJob, error) {
	if id, ok := strings.CutPrefix(hash, ArchivePrefix); ok {
		film, err := letterboxd.Fetch(c.HTTP, strings.TrimSpace(link))
		if err != nil {
			return APIJob{}, err
		}
		return c.startArchive(film, id, outDir)
	}
	film, movie, api, err := c.lookup(link)
	if err != nil {
		return APIJob{}, err
	}
	var t *yts.Torrent
	for i := range movie.Torrents {
		if strings.EqualFold(movie.Torrents[i].Hash, hash) {
			t = &movie.Torrents[i]
		}
	}
	if t == nil {
		return APIJob{}, errors.New("torrent introuvable pour ce film")
	}
	return c.Start(api, film, movie, t, outDir)
}

// Start downloads the release t of movie into outDir ("" = the films
// folder): it queues the film and, when this Core is the host, adds it to
// the engine right away.
//
// Adding a film (or a list) is asking for it now: it ends the global pause.
// The films paused before stay paused, the user resumes them if wanted.
func (c *Core) Start(api *yts.Client, film *letterboxd.Film, movie *yts.Movie, t *yts.Torrent, outDir string) (APIJob, error) {
	if outDir == "" {
		outDir = c.filmsDir()
	}
	c.endGlobalPause()
	imdb := movie.IMDbCode
	if imdb == "" && film != nil {
		imdb = film.IMDbID
	}
	j := jobs.Job{Title: movie.Title, Year: movie.Year, IMDbID: imdb, OutDir: outDir, Size: t.SizeBytes}
	if err := c.addTorrent(api, movie, t, &j); err != nil {
		return APIJob{}, err
	}
	return APIJob{Hash: j.Hash, Name: j.Name(), State: "pending"}, nil
}

// addTorrent fills j's Hash, Source and DownloadDir, adds the torrent to the
// engine when this Core is the host, and queues j. It uses the .torrent
// file, fetched in memory and kept in the state folder for the host, or the
// magnet link when the file cannot be fetched (e.g. the YTS domain is
// blocked by the ISP): only the info hash is needed. The raw files go to
// the disk of the film's folder.
func (c *Core) addTorrent(api *yts.Client, movie *yts.Movie, t *yts.Torrent, j *jobs.Job) error {
	j.DownloadDir = downloadsDir(j.OutDir)
	if err := os.MkdirAll(j.DownloadDir, 0o755); err != nil {
		return err
	}
	j.Hash = strings.ToLower(t.Hash)
	j.Source = yts.Magnet(movie, t)
	if data, err := api.FetchTorrent(t); err == nil {
		if h, err := infoHash(data); err == nil {
			if p, err := saveTorrent(h, data); err == nil {
				j.Hash, j.Source = h, p
			}
		}
	}
	if c.eng != nil {
		h, err := c.addSource(*j)
		if err != nil {
			dropSource(*j)
			return err
		}
		if h != "" {
			j.Hash = h
		}
		j.InEngine = true
		c.afterAdd(j.Hash)
	}
	if err := jobs.Add(*j); err != nil {
		dropSource(*j)
		return err
	}
	if j.InEngine {
		dropSource(*j) // the engine has it now
	}
	c.wake()
	return nil
}

// endGlobalPause lifts the global pause without resuming the films it
// paused.
func (c *Core) endGlobalPause() {
	if !jobs.Paused() {
		return
	}
	if err := jobs.SetPaused(false); err == nil {
		c.lastPaused.Store(false)
		c.logf("pause générale levée : nouveau téléchargement demandé")
	}
}

// afterAdd caps the upload of a torrent just added and keeps it paused
// while everything is paused.
func (c *Core) afterAdd(hash string) {
	_ = c.eng.SetUploadLimit(hash, c.UploadKBps) // non-fatal: the download runs anyway
	if jobs.Paused() {
		_ = c.eng.Stop(hash)
	}
}

// addSource gives j's torrent to the engine.
func (c *Core) addSource(j jobs.Job) (string, error) {
	if strings.HasPrefix(j.Source, "magnet:") {
		return c.eng.AddMagnet(j.Source, j.DownloadDir)
	}
	data, err := os.ReadFile(j.Source)
	if err != nil {
		return "", err
	}
	return c.eng.AddMetainfo(data, j.DownloadDir)
}

// infoHash is the info hash of a .torrent file.
func infoHash(data []byte) (string, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	return mi.HashInfoBytes().HexString(), nil
}

func saveTorrent(hash string, data []byte) (string, error) {
	if err := os.MkdirAll(torrentsDir(), 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(torrentsDir(), hash+".torrent")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	return p, os.Rename(tmp, p)
}

// dropSource removes the saved .torrent of a job that is over.
func dropSource(j jobs.Job) {
	if j.Source != "" && !strings.HasPrefix(j.Source, "magnet:") && filepath.Dir(j.Source) == torrentsDir() {
		os.Remove(j.Source)
	}
}
