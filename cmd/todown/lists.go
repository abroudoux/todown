package main

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// Letterboxd lists: a list link downloads all its films at once into
// <dossier>/<list name>/ (see core.ImportList), in the host.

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
	ctx := context.Background()
	switch {
	case len(args) == 0:
		return listShow(ctx)
	case len(args) == 1 && args[0] == "clear":
		cl, ok := connect(ctx)
		if !ok {
			return 1
		}
		if err := cl.ClearMissing(ctx); err != nil {
			return fail(err)
		}
		fmt.Printf("%s liste des films introuvables vidée\n", okStyle.Render("✓"))
		return 0
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"), len(args) == 3 && args[0] == "-o":
		parent, link := "", args[0]
		if len(args) == 3 {
			parent, link = args[1], args[2]
		}
		if err := ensureEngine(); err != nil {
			return fail(err)
		}
		cl, ok := connect(ctx)
		if !ok {
			return 1
		}
		r, err := cl.ImportListWait(ctx, link, parent)
		if err != nil {
			return fail(err)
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

func listShow(ctx context.Context) int {
	cl, ok := connect(ctx)
	if !ok {
		return 1
	}
	s, err := cl.Missing(ctx)
	if err != nil {
		return fail(err)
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
