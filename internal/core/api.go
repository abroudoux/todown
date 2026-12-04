package core

import "github.com/abroudoux/todown/internal/lists"

// The types below are what the app and `todown json …` show. They are moved
// as they were in cmd/todown (apiStatus, apiResolved…), JSON included.

type APITorrent struct {
	Hash    string `json:"hash"`
	Quality string `json:"quality"`
	Type    string `json:"type"`
	Codec   string `json:"codec"`
	Size    string `json:"size"`
	Seeds   int    `json:"seeds"`
	Peers   int    `json:"peers"`
	// Origin is where the version comes from: yts or archive (Internet
	// Archive, Hash is then ArchivePrefix + the item identifier).
	Origin string `json:"origin"`
	Page   string `json:"page,omitempty"` // web page of an archive.org item
	Note   string `json:"note,omitempty"` // shown with a version to check
	Sure   bool   `json:"sure,omitempty"` // archive.org item matching title, year and runtime
}

type APIFilm struct {
	Title    string       `json:"title"`
	Year     int          `json:"year"`
	IMDbID   string       `json:"imdb_id"`
	Cover    string       `json:"cover,omitempty"`
	Torrents []APITorrent `json:"torrents"`
	// Default is the hash of the version picked by default: the best YTS
	// quality, else the sure archive.org item, else "" (a proposed version
	// is never picked for the user).
	Default string `json:"default"`
}

type APIJob struct {
	Hash  string `json:"hash"`
	Name  string `json:"name"`
	State string `json:"state"` // pending, processing, done, failed
}

// APIDownload is one row of the app: a torrent of the engine, a todown job,
// or both.
type APIDownload struct {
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
	Job *APIJobInfo `json:"job,omitempty"`
}

type APIJobInfo struct {
	State  string `json:"state"` // pending, processing, done, failed, quota
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type APIStatus struct {
	Downloads    []APIDownload `json:"downloads"`
	Down         int64         `json:"down"`
	Up           int64         `json:"up"`
	Transmission bool          `json:"transmission"` // the torrent engine answers
	Engine       string        `json:"engine"`       // the engine in use: embedded or transmission
	// EngineConfigured is the engine chosen in the settings; it differs
	// from Engine until the host restarts.
	EngineConfigured string `json:"engine_configured"`
	// Busy: the host has work in progress (downloads, conversions,
	// imports); set by the host (package server).
	Busy           bool   `json:"busy"`
	Watcher        bool   `json:"watcher"`
	Agent          bool   `json:"agent"`
	OutDir         string `json:"out_dir"`
	SubtitlesReady bool   `json:"subtitles_ready"`
	Paused         bool   `json:"paused"`         // every download paused by the user
	CanPauseAll    bool   `json:"can_pause_all"`  // something is downloading
	CanResumeAll   bool   `json:"can_resume_all"` // something unfinished is paused
	// AllAction is the action of the global button: pause, resume, or ""
	// when there is nothing to pause or resume.
	AllAction string `json:"all_action"`
}

// APIResolved is what a pasted link points to: a film to pick a torrent for,
// or a list to download.
type APIResolved struct {
	Kind string        `json:"kind"` // film or list
	Film *APIFilm      `json:"film,omitempty"`
	List *APIListShort `json:"list,omitempty"`
}

type APIListShort struct {
	URL    string `json:"url"`
	Name   string `json:"name"`
	Folder string `json:"folder"` // name of the list's folder, created in Parent
	Parent string `json:"parent"` // default location: last one used for this list, else the films folder
	Dir    string `json:"dir"`
	Count  int    `json:"count"`
	// Films are the list's films, in its order; Skipped ones were left out
	// when it was last imported.
	Films []APIListFilm `json:"films"`
}

// APIListFilm is a film of a list.
type APIListFilm struct {
	Slug    string `json:"slug"`
	Name    string `json:"name"` // as shown on the list, e.g. "Faces (1968)"
	Skipped bool   `json:"skipped,omitempty"`
}

// APIMissingReport: the running import, the last one, and the list films
// that could not be downloaded.
type APIMissingReport struct {
	Importing string          `json:"importing"` // list name, "" if none
	Last      *lists.Report   `json:"last"`
	Missing   []lists.Missing `json:"missing"`
}

// DeleteResult reports a multiple removal.
type DeleteResult struct {
	Deleted int      `json:"deleted"`
	Errors  []string `json:"errors"`
}

// Film is a downloaded film to turn into an mkv.
type Film struct {
	Title  string
	Year   int
	IMDbID string
	Source string // downloaded file or folder
	OutDir string
	// Videos are the videos of a torrent holding several (episodes), as
	// paths inside Source: each becomes its own .mkv in a folder named after
	// the film. Empty for a single film.
	Videos []string
}

func (f Film) name() string { return filmLabel(f.Title, f.Year) }

// APITorrentPreview is where the analysis of an opened .torrent stands: the
// film recognized so far (nil when none), its videos, and whether the
// metadata files inside the torrent are still being read.
type APITorrentPreview struct {
	Hash      string   `json:"hash"`
	Name      string   `json:"name"`
	Size      int64    `json:"size"`
	Videos    []string `json:"videos"`
	Film      *APIFilm `json:"film,omitempty"`
	Searching bool     `json:"searching"`
	Note      string   `json:"note"`
}
