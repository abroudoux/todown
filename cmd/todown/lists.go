package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/lists"
)

// Letterboxd lists: a list link downloads all its films at once into
// <dossier>/<list name>/ (see core.ImportList).

const listUsage = `Usage:
  todown list [-o dossier] <lien-de-liste>
                                télécharge d'un coup tous les films d'une liste ou watchlist
                                Letterboxd dans <dossier>/<nom de la liste>/ (défaut: le
                                dossier des films, ou celui du dernier import de la liste)
  todown list                   films de listes qui n'ont pas pu être téléchargés
  todown list clear             vide cette liste de films introuvables

Les films déjà présents sont ignorés: réimporter une liste retente ceux qui manquaient.
`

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
		c, done, err := openCore(false, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		defer done()
		r, err := c.ImportList(link, parent)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		if r.Started > 0 {
			if err := startWatcher(); err != nil {
				fmt.Printf("  ✗ suivi en arrière-plan: %v\n", err)
			}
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

// startImport imports a list in the background (the app does not wait).
// parent is optional (see core.ImportList).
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
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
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
