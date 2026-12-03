package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/abroudoux/todown/internal/identify"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/paths"
	"github.com/abroudoux/todown/internal/torrentfile"
)

const (
	// metaWait bounds the reading of the metadata files inside a torrent.
	metaWait = 30 * time.Second
	// metaPollEvery is how often the analysis looks at those files.
	metaPollEvery = time.Second
)

// ErrNoSession means the torrent is not being analysed (cancelled, already
// started, or the host restarted).
var ErrNoSession = errors.New("ce torrent n'est plus en cours d'analyse : rouvre le fichier .torrent")

// torrentSession is a .torrent opened in the host, between its opening and
// « Télécharger » or « Annuler ». It lives in memory only: its engine torrent
// has no job, and Status hides it.
type torrentSession struct {
	info   torrentfile.Info
	isDir  bool   // multi-file torrent: its files are in <dir>/<Name>/
	dir    string // download folder of the analysis
	videos []torrentfile.File

	// Guesses in the order of trust: the .torrent's text and archive.org
	// first, then the contents read, then the names.
	early, content, late []identify.Guess
	best                 identify.Guess
	film                 *identify.Film
	note                 string
	searching            bool
	cancel               context.CancelFunc
}

func (s *torrentSession) guesses() []identify.Guess {
	return append(append(append([]identify.Guess{}, s.early...), s.content...), s.late...)
}

// OpenTorrent starts the analysis of the .torrent at p: the torrent is added
// to the engine with only its small metadata files wanted (none when it has
// none), the film is recognized from what is known at once, and the
// metadata files are read in the background once downloaded. No job is
// created: nothing big downloads before StartTorrent.
func (c *Core) OpenTorrent(ctx context.Context, p string) (APITorrentPreview, error) {
	if c.eng == nil {
		return APITorrentPreview{}, ErrNoEngine
	}
	info, err := torrentfile.Read(p)
	if err != nil {
		return APITorrentPreview{}, fmt.Errorf("fichier .torrent illisible : %w", err)
	}
	videos := torrentfile.Videos(info)
	if len(videos) == 0 {
		return APITorrentPreview{}, errors.New("ce torrent ne contient aucune vidéo")
	}
	hash := strings.ToLower(info.Hash)
	if s := c.session(hash); s != nil {
		return c.TorrentPreview(hash) // opened again while analysed
	}
	if j := jobOf(hash); j.Hash != "" {
		return APITorrentPreview{}, fmt.Errorf("%s est déjà dans la liste des téléchargements", j.Name())
	}

	s := &torrentSession{info: info, isDir: isDirTorrent(info.Data), dir: downloadsDir(""), videos: videos}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return APITorrentPreview{}, err
	}
	if _, err := saveTorrent(hash, info.Data); err != nil {
		return APITorrentPreview{}, err
	}
	if err := c.addAnalysis(s, s.dir); err != nil {
		os.Remove(filepath.Join(torrentsDir(), hash+".torrent"))
		return APITorrentPreview{}, err
	}

	// What the .torrent tells at once.
	torrentText := identify.FromText(info.Comment + "\n" + info.Name)
	if torrentText.From != "" {
		torrentText.From = "torrent"
	}
	s.early = []identify.Guess{torrentText}
	if id := torrentfile.ArchiveOrgID(info); id != "" {
		actx, cancel := context.WithTimeout(ctx, 15*time.Second)
		g, err := identify.ArchiveOrg(actx, c.HTTP, id)
		cancel()
		if err != nil {
			c.logf("%s: archive.org : %v", info.Name, err)
		}
		s.early = append(s.early, g)
	}
	s.late = []identify.Guess{identify.FromName(info.Name), identify.FromName(path.Base(biggest(videos).Path))}
	s.best = identify.Best(s.guesses()...)
	if f, ok := identify.Resolve(ctx, c.HTTP, s.best); ok {
		s.film = &f
	}
	s.note = recognizedNote(s.best, s.film)

	metas := torrentfile.MetaFiles(info)
	s.searching = len(metas) > 0
	bg, cancel := context.WithTimeout(context.Background(), c.metaWait)
	s.cancel = cancel

	c.tmu.Lock()
	c.sessions[hash] = s
	c.tmu.Unlock()

	if s.searching {
		go c.readMetaFiles(bg, hash, metas)
	} else {
		cancel()
	}
	return c.TorrentPreview(hash)
}

// addAnalysis adds the session's torrent to the engine in dir, upload
// capped, with only its metadata files wanted.
func (c *Core) addAnalysis(s *torrentSession, dir string) error {
	h, err := c.eng.AddMetainfo(s.info.Data, dir)
	if err != nil {
		return err
	}
	if h != "" && !strings.EqualFold(h, s.info.Hash) {
		_ = c.eng.Remove(h, true)
		return fmt.Errorf("le moteur a donné l'empreinte %s au lieu de %s", h, s.info.Hash)
	}
	hash := strings.ToLower(s.info.Hash)
	_ = c.eng.SetUploadLimit(hash, c.UploadKBps) // non-fatal: the download runs anyway
	wanted := []int{}
	for _, f := range torrentfile.MetaFiles(s.info) {
		wanted = append(wanted, f.Index)
	}
	if err := c.eng.SetWanted(hash, wanted); err != nil {
		_ = c.eng.Remove(hash, true)
		return err
	}
	return nil
}

// readMetaFiles reads each metadata file of the torrent once the engine has
// it complete, until all are read or ctx ends (metaWait), and updates the
// film when they tell more.
func (c *Core) readMetaFiles(ctx context.Context, hash string, metas []torrentfile.File) {
	defer c.endSearch(hash)
	left := map[int]torrentfile.File{}
	for _, f := range metas {
		left[f.Index] = f
	}
	for len(left) > 0 {
		if files, err := c.eng.Files(hash); err == nil {
			for _, f := range files {
				m, ok := left[f.Index]
				if !ok || f.Done < f.Size {
					continue
				}
				delete(left, f.Index)
				g, ok := c.readMetaFile(hash, m)
				if ok {
					c.addContentGuess(ctx, hash, g)
				}
			}
		}
		if len(left) == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.metaPollEvery):
		}
	}
}

// readMetaFile reads one downloaded metadata file of the session's torrent.
func (c *Core) readMetaFile(hash string, m torrentfile.File) (identify.Guess, bool) {
	c.tmu.Lock()
	s := c.sessions[hash]
	if s == nil {
		c.tmu.Unlock()
		return identify.Guess{}, false
	}
	name, p := s.info.Name, filepath.Join(s.dir, s.info.Name)
	if s.isDir {
		p = filepath.Join(p, filepath.FromSlash(m.Path))
	}
	c.tmu.Unlock()
	f, err := os.Open(p)
	if err != nil {
		c.logf("%s: lecture de %s : %v", name, m.Path, err)
		return identify.Guess{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return identify.Guess{}, false
	}
	g := identify.FromText(string(data))
	if g.From == "" {
		return identify.Guess{}, false
	}
	g.From = "contenu:" + path.Base(m.Path)
	return g, true
}

// addContentGuess adds what a metadata file told and resolves the film
// again when the best guess changed.
func (c *Core) addContentGuess(ctx context.Context, hash string, g identify.Guess) {
	c.tmu.Lock()
	s := c.sessions[hash]
	if s == nil {
		c.tmu.Unlock()
		return
	}
	s.content = append(s.content, g)
	best := identify.Best(s.guesses()...)
	changed := best != s.best
	c.tmu.Unlock()
	if !changed {
		return
	}
	f, ok := identify.Resolve(ctx, c.HTTP, best)
	c.tmu.Lock()
	defer c.tmu.Unlock()
	if s := c.sessions[hash]; s != nil {
		s.best = best
		if ok {
			s.film = &f
		}
		s.note = recognizedNote(s.best, s.film)
	}
}

func (c *Core) endSearch(hash string) {
	c.tmu.Lock()
	defer c.tmu.Unlock()
	if s := c.sessions[hash]; s != nil {
		s.searching = false
	}
}

func (c *Core) session(hash string) *torrentSession {
	c.tmu.Lock()
	defer c.tmu.Unlock()
	return c.sessions[strings.ToLower(hash)]
}

// analysing reports whether hash is a torrent being analysed: not a
// download yet.
func (c *Core) analysing(hash string) bool { return c.session(hash) != nil }

// TorrentPreview is where the analysis of an opened torrent stands.
func (c *Core) TorrentPreview(hash string) (APITorrentPreview, error) {
	hash = strings.ToLower(hash)
	c.tmu.Lock()
	defer c.tmu.Unlock()
	s := c.sessions[hash]
	if s == nil {
		return APITorrentPreview{}, ErrNoSession
	}
	p := APITorrentPreview{Hash: hash, Name: s.info.Name, Videos: []string{}, Searching: s.searching, Note: s.note}
	for _, f := range s.info.Files {
		p.Size += f.Size
	}
	for _, v := range s.videos {
		p.Videos = append(p.Videos, v.Path)
	}
	if s.film != nil {
		p.Film = &APIFilm{Title: s.film.Title, Year: s.film.Year, IMDbID: s.film.IMDbID, Cover: s.film.Poster, Torrents: []APITorrent{}}
	}
	return p, nil
}

// StartTorrent downloads the videos of an analysed torrent into outDir (""
// = the films folder) and queues the film, like a YTS film. The film is the
// one of the Letterboxd link letterboxdLink when given, else the one
// recognized, else the title read from the torrent's name.
func (c *Core) StartTorrent(hash, outDir, letterboxdLink string) (APIJob, error) {
	if c.eng == nil {
		return APIJob{}, ErrNoEngine
	}
	hash = strings.ToLower(hash)
	s := c.session(hash)
	if s == nil {
		return APIJob{}, ErrNoSession
	}
	if outDir == "" {
		outDir = c.filmsDir()
	}

	j := jobs.Job{Hash: hash, OutDir: outDir, InEngine: true}
	c.tmu.Lock()
	switch {
	case s.film != nil:
		j.Title, j.Year, j.IMDbID = s.film.Title, s.film.Year, s.film.IMDbID
	case s.best.Title != "":
		j.Title, j.Year, j.IMDbID = s.best.Title, s.best.Year, s.best.IMDbID
	default:
		j.Title = identify.CleanName(s.info.Name)
	}
	c.tmu.Unlock()
	if j.Title == "" {
		j.Title = s.info.Name
	}
	if link := strings.TrimSpace(letterboxdLink); link != "" {
		lf, err := letterboxd.Fetch(c.HTTP, link)
		if err != nil {
			return APIJob{}, err
		}
		j.Title, j.Year, j.IMDbID = lf.Title, lf.Year, lf.IMDbID
	}
	for _, v := range s.videos {
		j.Size += v.Size
	}
	if len(s.videos) > 1 {
		for _, v := range s.videos {
			j.Videos = append(j.Videos, v.Path)
		}
	}

	// Room on the destination disk (raw files and mkv both go there), as
	// for list imports.
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return APIJob{}, err
	}
	free := paths.FreeBytes(outDir)
	left, mkv := c.committedOn(outDir)
	if need := left + j.Size + max(mkv, j.Size); free >= 0 && free-need < c.minFree {
		return APIJob{}, fmt.Errorf("pas assez de place sur le disque de destination (%d Go libres)", free>>30)
	}

	// The analysis is over: no more metadata reading.
	s.cancel()
	j.DownloadDir = downloadsDir(outDir)
	c.tmu.Lock()
	analysisDir := s.dir
	c.tmu.Unlock()
	if j.DownloadDir != analysisDir {
		// Another disk: the download goes to that disk's folder.
		if err := os.MkdirAll(j.DownloadDir, 0o755); err != nil {
			return APIJob{}, err
		}
		if err := c.removeTorrent(hash, ""); err != nil {
			return APIJob{}, err
		}
		if err := c.addAnalysis(s, j.DownloadDir); err != nil {
			c.forgetSession(hash)
			os.Remove(filepath.Join(torrentsDir(), hash+".torrent"))
			return APIJob{}, err
		}
		c.tmu.Lock()
		s.dir = j.DownloadDir
		c.tmu.Unlock()
	}

	c.endGlobalPause()
	wanted := make([]int, 0, len(s.videos))
	for _, v := range s.videos {
		wanted = append(wanted, v.Index)
	}
	if err := c.eng.SetWanted(hash, wanted); err != nil {
		return APIJob{}, err
	}
	// A torrent that finished its metadata files may be stopped (embedded:
	// never seeds; Transmission: selection done).
	if err := c.eng.Start(hash); err != nil {
		return APIJob{}, err
	}
	j.Source = filepath.Join(torrentsDir(), hash+".torrent")
	if err := jobs.Add(j); err != nil {
		return APIJob{}, err
	}
	dropSource(j) // the engine has it
	c.forgetSession(hash)
	c.logf("%s: téléchargement lancé depuis un .torrent", j.Name())
	c.wake()
	return APIJob{Hash: j.Hash, Name: j.Name(), State: "pending"}, nil
}

// CancelTorrent ends the analysis of an opened torrent: the torrent and the
// files it downloaded leave the engine, the kept .torrent is removed. A
// torrent no longer analysed is already cancelled.
func (c *Core) CancelTorrent(hash string) error {
	if c.eng == nil {
		return ErrNoEngine
	}
	hash = strings.ToLower(hash)
	s := c.session(hash)
	if s == nil {
		return nil
	}
	s.cancel()
	if err := c.removeTorrent(hash, ""); err != nil {
		return err
	}
	c.forgetSession(hash)
	os.Remove(filepath.Join(torrentsDir(), hash+".torrent"))
	return nil
}

func (c *Core) forgetSession(hash string) {
	c.tmu.Lock()
	defer c.tmu.Unlock()
	if s := c.sessions[hash]; s != nil {
		s.cancel()
		delete(c.sessions, hash)
	}
}

// DropStaleAnalyses removes from the engine the torrents of analyses left by
// a host that stopped (their sessions lived in memory): a torrent of the
// engine whose .torrent is kept in the state folder without any job. Only
// the host calls it, when it starts.
func (c *Core) DropStaleAnalyses() int {
	if c.eng == nil {
		return 0
	}
	kept, _ := filepath.Glob(filepath.Join(torrentsDir(), "*.torrent"))
	n := 0
	for _, p := range kept {
		hash := strings.ToLower(strings.TrimSuffix(filepath.Base(p), ".torrent"))
		if c.analysing(hash) || jobOf(hash).Hash != "" {
			continue
		}
		if _, err := c.eng.Get(hash); err != nil {
			continue // not in the engine: a film queued for the host, or nothing
		}
		if err := c.eng.Remove(hash, true); err != nil {
			continue
		}
		os.Remove(p)
		n++
	}
	return n
}

// recognizedNote tells the user how the film was recognized.
func recognizedNote(best identify.Guess, film *identify.Film) string {
	if film == nil {
		return "Film non reconnu : colle son lien Letterboxd"
	}
	switch {
	case best.From == "torrent":
		return "Film reconnu grâce aux informations du .torrent"
	case best.From == "archive.org":
		return "Film reconnu grâce à archive.org"
	case strings.HasPrefix(best.From, "contenu:"):
		return "Film reconnu grâce au fichier " + strings.TrimPrefix(best.From, "contenu:")
	}
	return "Film reconnu grâce au nom du fichier"
}

func biggest(fs []torrentfile.File) torrentfile.File {
	var b torrentfile.File
	for _, f := range fs {
		if f.Size > b.Size {
			b = f
		}
	}
	return b
}

// isDirTorrent reports whether the .torrent data holds several files (kept
// in a folder named after the torrent).
func isDirTorrent(data []byte) bool {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return false
	}
	info, err := mi.UnmarshalInfo()
	return err == nil && info.IsDir()
}
