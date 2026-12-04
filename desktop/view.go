package main

import (
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/lists"
)

// The view-model of the main window: every text the window shows (badges,
// lines, labels, status bar) is decided here, the page only displays it.

// Row is one line of the downloads list.
type Row struct {
	Hash string `json:"hash"`
	Name string `json:"name"`
	// Icon: downloading, paused, finished, waiting, processing, done or
	// error (the page draws a symbol for each).
	Icon     string  `json:"icon"`
	Badge    string  `json:"badge"`
	Line     string  `json:"line"`
	Progress float64 `json:"progress"` // 0-1
	ShowBar  bool    `json:"show_bar"`
	// Paused: paused or finished (the bar is dimmed, the button resumes).
	Paused      bool   `json:"paused"`
	Failed      bool   `json:"failed"`
	CanToggle   bool   `json:"can_toggle"`   // pause/resume button
	ToggleLabel string `json:"toggle_label"` // « Reprendre » or « Mettre en pause »
	CanPlay     bool   `json:"can_play"`     // the mkv is ready (« Lire »)
}

// MissingFilm is a film of a list that could not be downloaded.
type MissingFilm struct {
	ID     string `json:"id"` // what RemoveMissing takes
	Name   string `json:"name"`
	Reason string `json:"reason"`
	// CanAdd: found on Internet Archive by its title, to check in the add
	// sheet opened on Link (the film's Letterboxd link) before adding it.
	CanAdd bool   `json:"can_add"`
	Link   string `json:"link"`
}

// MissingGroup gathers the films of one list.
type MissingGroup struct {
	List  string        `json:"list"`
	URL   string        `json:"url"`
	Films []MissingFilm `json:"films"`
}

// MissingView is the « Non téléchargés » sheet.
type MissingView struct {
	Importing string         `json:"importing"`
	CanRetry  bool           `json:"can_retry"` // no import running
	Groups    []MissingGroup `json:"groups"`
}

// MainView is everything the main window shows.
type MainView struct {
	Rows       []Row  `json:"rows"`
	EmptyTitle string `json:"empty_title"`
	EmptyText  string `json:"empty_text"`

	// Global button: AllAction is pause, resume or "" (disabled).
	AllAction  string `json:"all_action"`
	AllLabel   string `json:"all_label"`
	AllHelp    string `json:"all_help"`
	AllEnabled bool   `json:"all_enabled"`

	// Status bar.
	Down       string `json:"down"`
	Up         string `json:"up"`
	Message    string `json:"message"`
	EngineOK   bool   `json:"engine_ok"`
	EngineHelp string `json:"engine_help"`

	OutDir string `json:"out_dir"`
	// EngineNote: a new engine was chosen and waits for the downloads in
	// progress to finish ("" otherwise).
	EngineNote string `json:"engine_note"`

	Texts Texts `json:"texts"`

	// Notices: what the migration of an older todown could not take over
	// (repeated at each launch until fixed); NoticeClose hides one.
	Notices     []string `json:"notices"`
	NoticeClose string   `json:"notice_close"`

	// Texts that depend on the platform.
	AddHelp     string `json:"add_help"`     // tooltip of +
	AddHint     string `json:"add_hint"`     // under the link field
	RevealLabel string `json:"reveal_label"` // « Afficher dans le Finder »…
	// MenuShortcuts: the menu bar handles ⌘N and ⌘⌫ (macOS); elsewhere the
	// page handles Ctrl+N itself.
	MenuShortcuts bool `json:"menu_shortcuts"`

	// « Non téléchargés » button, shown when MissingCount > 0.
	MissingCount int         `json:"missing_count"`
	MissingHelp  string      `json:"missing_help"`
	Missing      MissingView `json:"missing"`
}

// Texts are the fixed labels of the page that change with its state.
type Texts struct {
	Play            string `json:"play"`
	Remove          string `json:"remove"`
	RemoveSelection string `json:"remove_selection"`
	RetryList       string `json:"retry_list"`
	Searching       string `json:"searching"`
	Adding          string `json:"adding"`
	Starting        string `json:"starting"`
	// CheckAndAdd opens the add sheet on a film of « Non téléchargés »
	// found on Internet Archive.
	CheckAndAdd string `json:"check_and_add"`
}

var texts = Texts{
	Play:            "Lire",
	Remove:          "Retirer…",
	RemoveSelection: "Retirer la sélection…",
	RetryList:       "Réessayer la liste",
	Searching:       "Recherche…",
	Adding:          "Ajout…",
	Starting:        "Lancement…",
	CheckAndAdd:     "Vérifier et ajouter",
}

// EnginePendingNote is shown while the host still runs the old engine.
const EnginePendingNote = "Le nouveau moteur prendra le relais dès que les téléchargements en cours seront terminés."

// Confirm is the confirmation of a removal.
type Confirm struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	Button  string `json:"button"`
}

func confirmDelete(n int) Confirm {
	c := Confirm{
		Title:   "Retirer ce film de todown ?",
		Message: "Les téléchargements en cours sont arrêtés et leurs fichiers partiels effacés. Les films terminés restent sur ton disque.",
		Button:  "Retirer",
	}
	if n > 1 {
		c.Title = fmt.Sprintf("Retirer ces %d films de todown ?", n)
	}
	return c
}

// shortcut is the menu key of the platform: ⌘ on macOS, Ctrl elsewhere.
func shortcut(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

func revealLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "Afficher dans le Finder"
	case "windows":
		return "Afficher dans l'Explorateur"
	}
	return "Ouvrir le dossier"
}

func mainView(s core.APIStatus, m core.APIMissingReport) MainView {
	v := MainView{
		Notices:     []string{},
		NoticeClose: "Fermer",
		Rows:        []Row{},
		EmptyTitle:  "Aucun téléchargement",
		EmptyText:   "Clique sur + (" + shortcut("N") + ") ou glisse un lien Letterboxd ici : un film, ou une liste à suivre.",
		AllAction:   s.AllAction,
		AllEnabled:  s.AllAction != "",
		Down:        formatRate(s.Down),
		Up:          formatRate(s.Up),
		EngineOK:    s.Transmission,
		OutDir:      s.OutDir,
		Missing:     missingView(m),
		Texts:       texts,

		AddHelp:       "Ajouter un film ou une liste depuis un lien Letterboxd (" + shortcut("N") + ")",
		AddHint:       "Colle (" + shortcut("V") + ") le lien d'un film, d'une liste ou d'une watchlist Letterboxd. Tu peux aussi glisser un lien sur la fenêtre.",
		RevealLabel:   revealLabel(),
		MenuShortcuts: runtime.GOOS == "darwin",
	}
	for _, d := range s.Downloads {
		v.Rows = append(v.Rows, row(d))
	}
	if s.AllAction == "resume" {
		v.AllLabel, v.AllHelp = "Tout reprendre", "Reprendre tous les téléchargements"
	} else {
		v.AllLabel, v.AllHelp = "Tout mettre en pause", "Mettre en pause tous les téléchargements (ajouter un film ou une liste lève la pause)"
	}

	daemon := s.Engine == "transmission"
	switch {
	case daemon && s.Transmission:
		v.EngineHelp = "transmission-daemon actif"
	case daemon:
		v.EngineHelp = "transmission-daemon arrêté"
	case s.Transmission:
		v.EngineHelp = "moteur de téléchargement actif"
	default:
		v.EngineHelp = "moteur de téléchargement arrêté"
	}
	switch {
	case m.Importing != "":
		v.Message = "import de « " + m.Importing + " » en cours…"
	case !s.Transmission && daemon && runtime.GOOS == "darwin":
		v.Message = "transmission-daemon arrêté · brew services start transmission-cli"
	case !s.Transmission:
		v.Message = v.EngineHelp
	case s.Paused:
		v.Message = "tout est en pause"
	default:
		v.Message = "suivi en cours"
	}

	if s.EngineConfigured != "" && s.EngineConfigured != s.Engine {
		v.EngineNote = EnginePendingNote
	}

	v.MissingCount = len(m.Missing)
	if v.MissingCount == 1 {
		v.MissingHelp = "1 film de liste n'a pas pu être téléchargé"
	} else if v.MissingCount > 1 {
		v.MissingHelp = fmt.Sprintf("%d films de listes n'ont pas pu être téléchargés", v.MissingCount)
	}
	return v
}

func missingView(m core.APIMissingReport) MissingView {
	v := MissingView{Importing: m.Importing, CanRetry: m.Importing == "", Groups: []MissingGroup{}}
	index := map[string]int{}
	for _, f := range m.Missing {
		i, ok := index[f.URL]
		if !ok {
			i = len(v.Groups)
			index[f.URL] = i
			v.Groups = append(v.Groups, MissingGroup{List: f.List, URL: f.URL})
		}
		mf := MissingFilm{ID: missingID(f), Name: f.Name, Reason: f.Reason}
		if f.Archive != "" && f.Film != "" {
			mf.CanAdd, mf.Link = true, f.Film
		}
		v.Groups[i].Films = append(v.Groups[i].Films, mf)
	}
	return v
}

// missingID is the id core.RemoveMissing takes.
func missingID(f lists.Missing) string { return f.URL + "/" + f.Slug }

func row(d core.APIDownload) Row {
	inEngine := d.State != "removed"
	r := Row{
		Hash:     d.Hash,
		Name:     d.Name,
		Icon:     icon(d),
		Badge:    badge(d),
		Line:     line(d),
		Progress: math.Min(math.Max(d.Progress, 0), 1),
		Paused:   d.State == "paused" || d.State == "finished",
		Failed:   d.State == "error" || (d.Job != nil && d.Job.State == "failed"),
		CanPlay:  d.Job != nil && d.Job.State == "done",
	}
	r.ShowBar = inEngine && d.Progress < 1 && d.State != "error"
	r.CanToggle = inEngine && d.Progress < 1
	if r.Paused {
		r.ToggleLabel = "Reprendre"
	} else {
		r.ToggleLabel = "Mettre en pause"
	}
	return r
}

func jobState(d core.APIDownload) string {
	if d.Job == nil {
		return ""
	}
	return d.Job.State
}

func icon(d core.APIDownload) string {
	switch j := jobState(d); {
	case d.State == "error" || j == "failed":
		return "error"
	case j == "done":
		return "done"
	case j == "processing" || j == "quota":
		return "processing"
	}
	switch d.State {
	case "paused":
		return "paused"
	case "seeding", "finished":
		return "finished"
	case "checking", "queued":
		return "waiting"
	}
	return "downloading"
}

func badge(d core.APIDownload) string {
	switch jobState(d) {
	case "done":
		return "Prêt"
	case "failed":
		return "Échec"
	case "processing":
		return "Sous-titres…"
	case "quota":
		return "Quota sous-titres"
	}
	switch d.State {
	case "seeding", "finished":
		if d.Job == nil {
			return "Terminé"
		}
		return "En attente"
	case "paused":
		return "En pause"
	case "checking":
		return "Vérification"
	case "queued":
		return "En file d'attente"
	case "error":
		return "Erreur"
	case "removed":
		return ""
	}
	return strconv.Itoa(int(math.Floor(d.Progress*100))) + " %"
}

func line(d core.APIDownload) string {
	if d.Error != "" {
		return d.Error
	}
	j := d.Job
	switch jobState(d) {
	case "failed":
		if j.Error != "" {
			return j.Error
		}
		return "Échec du post-traitement"
	case "quota":
		e := j.Error
		if e == "" {
			e = "Quota OpenSubtitles atteint"
		}
		return e + " · reprise automatique"
	case "processing":
		return "Recherche et synchronisation des sous-titres, création du mkv"
	}
	var parts []string
	switch d.State {
	case "downloading":
		parts = append(parts, formatBytes(d.Size-d.Left)+" sur "+formatBytes(d.Size), "↓ "+formatRate(d.Down))
		if d.Up > 0 {
			parts = append(parts, "↑ "+formatRate(d.Up))
		}
		parts = append(parts, fmt.Sprintf("%d/%d pairs", d.Seeders, d.Peers))
		if e := formatETA(d.ETA); e != "" {
			parts = append(parts, e+" restantes")
		}
	case "seeding", "finished":
		// No seeding: no ratio to show.
		parts = append(parts, formatBytes(d.Size))
		if jobState(d) == "done" {
			parts = append(parts, "mkv + sous-titres FR/EN")
		}
	case "paused":
		parts = append(parts, formatBytes(d.Size-d.Left)+" sur "+formatBytes(d.Size))
	case "removed":
		if jobState(d) == "done" {
			parts = append(parts, "mkv + sous-titres FR/EN")
		} else {
			parts = append(parts, "Retiré du moteur de téléchargement")
		}
	default:
		parts = append(parts, formatBytes(d.Size))
	}
	return strings.Join(parts, " · ")
}

// formatBytes writes a size the way the Finder does, in French: decimal
// units, 0 decimals in Ko, 1 in Mo, 2 from Go, trailing zeros dropped.
func formatBytes(n int64) string {
	switch {
	case n <= 0:
		return "0 Ko"
	case n < 1000:
		return fmt.Sprintf("%d octets", n)
	}
	units := []struct {
		name     string
		size     float64
		decimals int
	}{{"Ko", 1e3, 0}, {"Mo", 1e6, 1}, {"Go", 1e9, 2}, {"To", 1e12, 2}}
	i := 0
	for i+1 < len(units) && float64(n) >= units[i+1].size {
		i++
	}
	// 999 600 octets round to 1000 Ko: that is 1 Mo.
	for i+1 < len(units) && roundTo(float64(n)/units[i].size, units[i].decimals) >= 1000 {
		i++
	}
	u := units[i]
	s := strconv.FormatFloat(float64(n)/u.size, 'f', u.decimals, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return strings.Replace(s, ".", ",", 1) + " " + u.name
}

func roundTo(x float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(x*p) / p
}

func formatRate(n int64) string {
	if n <= 0 {
		return "0 Ko/s"
	}
	return formatBytes(n) + "/s"
}

// formatETA: « 1 j 2 h », « 1 h 5 min », « 3 min », « 42 s »; "" when unknown.
func formatETA(s int64) string {
	if s <= 0 {
		return ""
	}
	d, h, m := s/86400, (s%86400)/3600, (s%3600)/60
	switch {
	case d > 0:
		return fmt.Sprintf("%d j %d h", d, h)
	case h > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	case m > 0:
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d s", s)
}

// shortHome writes ~/films/x for <home>/films/x (not on Windows).
func shortHome(path, home string) string {
	if home == "" || runtime.GOOS == "windows" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}
