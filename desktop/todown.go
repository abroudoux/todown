package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/core"
)

// todownHost is the part of the host's API the main window uses
// (*client.Client).
type todownHost interface {
	Status(ctx context.Context) (core.APIStatus, error)
	Missing(ctx context.Context) (core.APIMissingReport, error)
	Resolve(ctx context.Context, link string) (core.APIResolved, error)
	Add(ctx context.Context, link, hash string, o client.AddOptions) (core.APIJob, error)
	ImportList(ctx context.Context, link, parent string, skip []string) error
	Pause(ctx context.Context, hash string, pause bool) error
	PauseAll(ctx context.Context, pause bool) error
	Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error)
	RemoveMissing(ctx context.Context, ids ...string) error
	AddMissing(ctx context.Context, id, hash string) (core.APIJob, error)
	ClearMissing(ctx context.Context) error
	// Restart stops the host gracefully and starts it again (engine switch).
	Restart(ctx context.Context) error
	OpenTorrent(ctx context.Context, path string) (core.APITorrentPreview, error)
	TorrentPreview(ctx context.Context, hash string) (core.APITorrentPreview, error)
	StartTorrent(ctx context.Context, hash, outDir, letterboxd string) (core.APIJob, error)
	CancelTorrent(ctx context.Context, hash string) error
}

// Todown is the Wails service of the main window. Like Setup, it is a
// client of the todown host and holds no logic of its own beyond turning
// the host's answers into what the window shows.
type Todown struct {
	connect func(ctx context.Context) (todownHost, error)
	// pickDir shows the native folder picker; "" means cancelled.
	pickDir func(title, start string) (string, error)
	// reveal shows a file in the file manager; open opens a file or a
	// folder with its default app.
	reveal func(path string) error
	open   func(path string) error
	exists func(path string) bool
	home   string
	// showSettings opens the settings window.
	showSettings func()
	// links holds the link of a todown:// link until the window takes it.
	links *linkInbox
	// migration: its warnings go to the window.
	migration *migration
	// switching: an engine switch (host restart) is under way.
	switching sync.Mutex
}

// NewTodown reaches the host through connect (shared with Setup).
func NewTodown(connect func(ctx context.Context) (todownHost, error), pickDir func(title, start string) (string, error), open func(path string) error) *Todown {
	home, _ := os.UserHomeDir()
	return &Todown{connect: connect, pickDir: pickDir, reveal: revealInFileManager, open: open, exists: fileExists, home: home}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// TakeLink returns the Letterboxd link of the todown:// link that opened
// the app (betterboxd « Download with todown »), or the absolute path of the
// .torrent file opened with it (ends in .torrent), once; "" when none.
func (s *Todown) TakeLink() string {
	if s.links == nil {
		return ""
	}
	return s.links.take()
}

// Status is the main window: downloads, global button, status bar and the
// films not downloaded.
func (s *Todown) Status(ctx context.Context) (MainView, error) {
	h, err := s.connect(ctx)
	if err != nil {
		return MainView{}, err
	}
	st, err := h.Status(ctx)
	if err != nil {
		return MainView{}, err
	}
	if s.switchEngine(ctx, h, st) {
		if st, err = h.Status(ctx); err != nil {
			return MainView{}, err
		}
	}
	m, err := h.Missing(ctx)
	if err != nil {
		return MainView{}, err
	}
	v := mainView(st, m)
	v.Notices = s.migration.view().Warnings
	return v, nil
}

// switchEngine restarts the host when the engine chosen in the settings is
// not the one it runs and it has nothing in progress: the new host starts
// with the new engine. It reports whether the host was restarted.
func (s *Todown) switchEngine(ctx context.Context, h todownHost, st core.APIStatus) bool {
	if st.EngineConfigured == "" || st.EngineConfigured == st.Engine || st.Busy {
		return false
	}
	if !s.switching.TryLock() {
		return false
	}
	defer s.switching.Unlock()
	return h.Restart(ctx) == nil
}

// switchEngineIfIdle is the same check without the window (it may be
// hidden): main runs it with the keep-alive.
func (s *Todown) switchEngineIfIdle(ctx context.Context) {
	h, err := s.connect(ctx)
	if err != nil {
		return
	}
	if st, err := h.Status(ctx); err == nil {
		s.switchEngine(ctx, h, st)
	}
}

// watchEngine runs switchEngineIfIdle every period until ctx ends.
func (s *Todown) watchEngine(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.switchEngineIfIdle(ctx)
		}
	}
}

// Missing is the « Non téléchargés » sheet alone.
func (s *Todown) Missing(ctx context.Context) (MissingView, error) {
	h, err := s.connect(ctx)
	if err != nil {
		return MissingView{}, err
	}
	m, err := h.Missing(ctx)
	if err != nil {
		return MissingView{}, err
	}
	return missingView(m), nil
}

// Version is one line of the versions table of a film.
type Version struct {
	Hash    string `json:"hash"`
	Quality string `json:"quality"`
	Source  string `json:"source"`
	Codec   string `json:"codec"`
	Size    string `json:"size"`
	Seeds   string `json:"seeds"`
	// Page is the archive.org page of an Internet Archive version, and Note
	// what to check before picking it (a version found by its title only).
	Page string `json:"page"`
	Note string `json:"note"`
	// Check marks a version to verify before picking it (it has a Note).
	Check bool `json:"check"`
}

// FilmPreview is the film sheet: Selected is the version picked by
// default (the best quality, chosen by the host).
type FilmPreview struct {
	Title    string    `json:"title"`
	Year     string    `json:"year"`
	Cover    string    `json:"cover"`
	Hint     string    `json:"hint"`
	Versions []Version `json:"versions"`
	Selected string    `json:"selected"`
}

// ListPreview is the list sheet: its films go to <Parent>/<Folder>.
type ListPreview struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Count    string `json:"count"`
	Folder   string `json:"folder"`
	Parent   string `json:"parent"`
	Location string `json:"location"` // <Parent>/<Folder>, ~ for the home folder
	Hint     string `json:"hint"`
	// Films are the list's films, to pick from: all of them but those left
	// out of its last import are selected.
	Films []ListFilm `json:"films"`
}

// ListFilm is a film of the list sheet.
type ListFilm struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
}

// Preview is what a link points to.
type Preview struct {
	Kind string       `json:"kind"` // film or list
	Link string       `json:"link"` // the cleaned link, to give back to Add
	Film *FilmPreview `json:"film"`
	List *ListPreview `json:"list"`
}

// ErrNotLetterboxd is the answer to a link from elsewhere.
var ErrNotLetterboxd = errors.New("Ce n'est pas un lien Letterboxd.")

// letterboxdLink trims s and checks it is a Letterboxd link.
func letterboxdLink(s string) (string, error) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", ErrNotLetterboxd
	}
	switch strings.ToLower(u.Hostname()) {
	case "letterboxd.com", "www.letterboxd.com", "boxd.it":
		return s, nil
	}
	return "", ErrNotLetterboxd
}

// Resolve looks up a Letterboxd link (typed, or dropped on the window).
func (s *Todown) Resolve(ctx context.Context, link string) (Preview, error) {
	link, err := letterboxdLink(link)
	if err != nil {
		return Preview{}, err
	}
	h, err := s.connect(ctx)
	if err != nil {
		return Preview{}, err
	}
	r, err := h.Resolve(ctx, link)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{Kind: r.Kind, Link: link}
	switch {
	case r.Film != nil:
		f := r.Film
		fp := &FilmPreview{
			Title: f.Title, Cover: httpsOnly(f.Cover), Versions: []Version{},
			Hint: "Choisis une version. Les sous-titres FR et EN seront ajoutés automatiquement.",
		}
		if f.Year > 0 {
			fp.Year = strconv.Itoa(f.Year)
		}
		lastYTS := ""
		for _, t := range f.Torrents {
			fp.Versions = append(fp.Versions, versionLine(t))
			// A version found on Internet Archive by its title only is never
			// picked for the user, even as the host's default.
			if t.Hash == f.Default && !(t.Origin == originArchive && !t.Sure) {
				fp.Selected = t.Hash
			}
			if t.Origin != originArchive {
				lastYTS = t.Hash
			}
		}
		// Without a default, the last YTS version (the best); a version found
		// on Internet Archive by its title only is never picked for the user.
		if fp.Selected == "" {
			fp.Selected = lastYTS
		}
		p.Film = fp
	case r.List != nil:
		l := r.List
		p.List = &ListPreview{
			URL: l.URL, Name: l.Name, Folder: l.Folder, Parent: l.Parent,
			Count:    filmsCount(l.Count),
			Location: shortHome(filepath.Join(l.Parent, l.Folder), s.home),
			Hint:     "Décoche les films que tu ne veux pas. Les autres sont téléchargés d'un coup dans un dossier au nom de la liste, avec les sous-titres FR et EN. Ceux que tu as déjà sont ignorés.",
			Films:    make([]ListFilm, 0, len(l.Films)),
		}
		for _, f := range l.Films {
			p.List.Films = append(p.List.Films, ListFilm{Slug: f.Slug, Name: f.Name, Selected: !f.Skipped})
		}
	}
	return p, nil
}

// originArchive is core.APITorrent.Origin of an Internet Archive version.
const originArchive = "archive"

// versionLine is a line of the versions table.
func versionLine(t core.APITorrent) Version {
	if t.Origin == originArchive {
		return Version{Hash: t.Hash, Quality: t.Quality, Source: "Internet Archive", Size: t.Size, Page: archivePage(t.Page), Note: t.Note, Check: t.Note != ""}
	}
	return Version{Hash: t.Hash, Quality: t.Quality, Source: t.Type, Codec: t.Codec, Size: t.Size, Seeds: strconv.Itoa(t.Seeds)}
}

// archivePage keeps the page of an Internet Archive version only when it is
// an https archive.org page (the window opens it in the browser).
func archivePage(link string) string {
	link = httpsOnly(link)
	if u, err := url.Parse(link); err != nil || !strings.EqualFold(u.Hostname(), "archive.org") {
		return ""
	}
	return link
}

// httpsOnly keeps a cover link only when it is https (the page loads it).
func httpsOnly(link string) string {
	if u, err := url.Parse(link); err == nil && u.Scheme == "https" && u.Host != "" {
		return link
	}
	return ""
}

func filmsCount(n int) string {
	if n == 1 {
		return "1 film"
	}
	return strconv.Itoa(n) + " films"
}

// Add downloads the version hash of the film at link.
func (s *Todown) Add(ctx context.Context, link, hash string) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	_, err = h.Add(ctx, link, hash, client.AddOptions{})
	return err
}

// ImportList downloads every film of the list into <parent>/<list name>;
// parent "" is the host's default (last place used for this list, else the
// films folder). skip leaves films (slugs) out, and is remembered for the
// list. It returns once the import has started.
func (s *Todown) ImportList(ctx context.Context, link, parent string, skip []string) error {
	if skip == nil {
		skip = []string{} // nil would mean « as last time »
	}
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.ImportList(ctx, link, parent, skip)
}

// ListLocation is a place chosen for a list; Parent "" means cancelled.
type ListLocation struct {
	Parent   string `json:"parent"`
	Location string `json:"location"`
}

// ChooseListLocation is « Modifier… » of the list sheet: the native folder
// picker, from the current place.
func (s *Todown) ChooseListLocation(ctx context.Context, parent, folder string) (ListLocation, error) {
	if s.pickDir == nil {
		return ListLocation{}, errors.New("sélecteur de dossier indisponible")
	}
	dir, err := s.pickDir("Emplacement de la liste", parent)
	if err != nil {
		return ListLocation{}, fmt.Errorf("sélecteur de dossier : %w", err)
	}
	if dir == "" {
		return ListLocation{}, nil
	}
	return ListLocation{Parent: dir, Location: shortHome(filepath.Join(dir, folder), s.home)}, nil
}

// TorrentPreview is the add sheet of an opened .torrent: the film
// recognized so far (else the torrent's name as title), its size and
// videos, and whether the torrent's own files are still being read.
type TorrentPreview struct {
	Hash  string `json:"hash"`
	Title string `json:"title"`
	Year  string `json:"year"`
	Cover string `json:"cover"`
	Size  string `json:"size"`
	// Videos are the names of the videos; VideosLabel says what becomes of
	// them when there are several ("" for one).
	Videos      []string `json:"videos"`
	VideosLabel string   `json:"videos_label"`
	Searching   bool     `json:"searching"`
	// Status is shown while Searching.
	Status string `json:"status"`
	// Note tells how the film was recognized (from the host).
	Note string `json:"note"`
	// Recognized: a film was found (else the Letterboxd field comes first).
	Recognized bool `json:"recognized"`
	// Parent is the folder the film goes to by default (the films folder),
	// Location the same for display; only OpenTorrent fills them.
	Parent   string `json:"parent"`
	Location string `json:"location"`
}

func torrentView(p core.APITorrentPreview) TorrentPreview {
	v := TorrentPreview{Hash: p.Hash, Title: p.Name, Size: formatBytes(p.Size), Videos: []string{}, Searching: p.Searching, Note: p.Note}
	if f := p.Film; f != nil {
		v.Recognized = true
		v.Title, v.Cover = f.Title, httpsOnly(f.Cover)
		if f.Year > 0 {
			v.Year = strconv.Itoa(f.Year)
		}
	}
	for _, name := range p.Videos {
		v.Videos = append(v.Videos, path.Base(name)) // torrent paths use /
	}
	if n := len(v.Videos); n > 1 {
		v.VideosLabel = fmt.Sprintf("%d vidéos : un .mkv chacune, dans un dossier", n)
	}
	if v.Searching {
		v.Status = "Recherche d'informations dans le torrent…"
	}
	return v
}

// OpenTorrent starts the analysis of the .torrent at path (given by
// TakeLink) and returns the sheet at once; TorrentPreview completes it.
func (s *Todown) OpenTorrent(ctx context.Context, path string) (TorrentPreview, error) {
	h, err := s.connect(ctx)
	if err != nil {
		return TorrentPreview{}, err
	}
	p, err := h.OpenTorrent(ctx, path)
	if err != nil {
		return TorrentPreview{}, err
	}
	v := torrentView(p)
	v.Location = "Dossier des films"
	if st, err := h.Status(ctx); err == nil && st.OutDir != "" {
		v.Parent, v.Location = st.OutDir, shortHome(st.OutDir, s.home)
	}
	return v, nil
}

// TorrentPreview is where the analysis of an opened torrent stands.
func (s *Todown) TorrentPreview(ctx context.Context, hash string) (TorrentPreview, error) {
	h, err := s.connect(ctx)
	if err != nil {
		return TorrentPreview{}, err
	}
	p, err := h.TorrentPreview(ctx, hash)
	if err != nil {
		return TorrentPreview{}, err
	}
	return torrentView(p), nil
}

// StartTorrent downloads the torrent into outDir ("" = the films folder),
// as the film of the Letterboxd link letterboxd when one is typed.
func (s *Todown) StartTorrent(ctx context.Context, hash, outDir, letterboxd string) error {
	if strings.TrimSpace(letterboxd) != "" {
		l, err := letterboxdLink(letterboxd)
		if err != nil {
			return err
		}
		letterboxd = l
	} else {
		letterboxd = ""
	}
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	_, err = h.StartTorrent(ctx, hash, outDir, letterboxd)
	return err
}

// CancelTorrent removes the opened torrent (« Annuler », or the sheet
// closed another way).
func (s *Todown) CancelTorrent(ctx context.Context, hash string) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.CancelTorrent(ctx, hash)
}

// ChooseTorrentLocation is « Modifier… » of the sheet of a .torrent: the
// native folder picker, from the current place.
func (s *Todown) ChooseTorrentLocation(ctx context.Context, parent string) (ListLocation, error) {
	if s.pickDir == nil {
		return ListLocation{}, errors.New("sélecteur de dossier indisponible")
	}
	dir, err := s.pickDir("Emplacement du film", parent)
	if err != nil {
		return ListLocation{}, fmt.Errorf("sélecteur de dossier : %w", err)
	}
	if dir == "" {
		return ListLocation{}, nil
	}
	return ListLocation{Parent: dir, Location: shortHome(dir, s.home)}, nil
}

// Pause pauses (or resumes) one download.
func (s *Todown) Pause(ctx context.Context, hash string, pause bool) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.Pause(ctx, hash, pause)
}

func (s *Todown) PauseAll(ctx context.Context) error  { return s.pauseAll(ctx, true) }
func (s *Todown) ResumeAll(ctx context.Context) error { return s.pauseAll(ctx, false) }

func (s *Todown) pauseAll(ctx context.Context, pause bool) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.PauseAll(ctx, pause)
}

// ShowSettings opens the settings window (the ⚙ button; ⌘, on macOS).
func (s *Todown) ShowSettings() {
	if s.showSettings != nil {
		s.showSettings()
	}
}

// ConfirmDelete is the confirmation shown before removing n films.
func (s *Todown) ConfirmDelete(n int) Confirm { return confirmDelete(n) }

// Delete removes the films from todown: downloads in progress stop and
// their partial files go, finished films stay on disk. The error lists the
// films that could not be removed, one per line.
func (s *Todown) Delete(ctx context.Context, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	r, err := h.Delete(ctx, hashes...)
	if err != nil {
		return err
	}
	if len(r.Errors) > 0 {
		return errors.New(strings.Join(r.Errors, "\n"))
	}
	return nil
}

func (s *Todown) RemoveMissing(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.RemoveMissing(ctx, ids...)
}

func (s *Todown) ClearMissing(ctx context.Context) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.ClearMissing(ctx)
}

// AddMissing downloads the film id of « Non téléchargés » (a film found on
// Internet Archive, checked by the user) with the version hash, into its
// list folder; its line then leaves « Non téléchargés ».
func (s *Todown) AddMissing(ctx context.Context, id, hash string) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	_, err = h.AddMissing(ctx, id, hash)
	return err
}

// RetryList imports the list again, at its last place: the films already
// there, and those left out last time, are skipped.
func (s *Todown) RetryList(ctx context.Context, url string) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return h.ImportList(ctx, url, "", nil)
}

// download finds a row of the host's status, and the films folder.
func (s *Todown) download(ctx context.Context, hash string) (core.APIDownload, string, error) {
	h, err := s.connect(ctx)
	if err != nil {
		return core.APIDownload{}, "", err
	}
	st, err := h.Status(ctx)
	if err != nil {
		return core.APIDownload{}, "", err
	}
	for _, d := range st.Downloads {
		if d.Hash == hash {
			return d, st.OutDir, nil
		}
	}
	return core.APIDownload{}, st.OutDir, errors.New("ce film n'est plus dans todown")
}

// Reveal shows the film in the file manager: the mkv when ready, else the
// downloaded files, else the films folder. Only paths given by the host are
// opened, never one from the page.
func (s *Todown) Reveal(ctx context.Context, hash string) error {
	d, outDir, err := s.download(ctx, hash)
	if err != nil {
		return err
	}
	if d.Job != nil && d.Job.Output != "" && s.exists(d.Job.Output) {
		return s.reveal(d.Job.Output)
	}
	if d.Path != "" && s.exists(d.Path) {
		return s.reveal(d.Path)
	}
	return s.open(outDir)
}

// Play opens the finished mkv with the default player (double-click, or
// « Lire »); a film not ready yet is shown instead.
func (s *Todown) Play(ctx context.Context, hash string) error {
	d, _, err := s.download(ctx, hash)
	if err != nil {
		return err
	}
	if d.Job != nil && d.Job.State == "done" && d.Job.Output != "" && s.exists(d.Job.Output) {
		return s.open(d.Job.Output)
	}
	return s.Reveal(ctx, hash)
}

// OpenFilmsDir opens the films folder.
func (s *Todown) OpenFilmsDir(ctx context.Context) error {
	h, err := s.connect(ctx)
	if err != nil {
		return err
	}
	st, err := h.Status(ctx)
	if err != nil {
		return err
	}
	return s.open(st.OutDir)
}

// revealInFileManager shows path in the file manager (revealCommand is
// per platform).
func revealInFileManager(path string) error {
	cmd := revealCommand(path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// sharedHost is the one connection to the host the services share.
type sharedHost struct {
	mu sync.Mutex
	c  *client.Client
	// before runs before the first connection (waits for the migration).
	before func(ctx context.Context) error
	// held: todown is being uninstalled; nothing may reach (and so start
	// again) the host.
	held bool
}

// errUninstalling is what the services get while todown is uninstalled.
var errUninstalling = errors.New("todown est en cours de désinstallation")

// hold stops (held) or allows again the connections to the host.
func (h *sharedHost) hold(held bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.held = held
}

func (h *sharedHost) get(ctx context.Context) (*client.Client, error) {
	if h.before != nil {
		if err := h.before(ctx); err != nil {
			return nil, err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held {
		return nil, errUninstalling
	}
	if h.c == nil {
		c, err := client.Connect(ctx)
		if err != nil {
			return nil, err
		}
		h.c = c
	}
	return h.c, nil
}
