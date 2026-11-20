package main

// Machine-readable interface used by the macOS app:
//
//	todown json resolve <lien-letterboxd>        film + torrents disponibles
//	todown json add <lien-letterboxd> <hash>     télécharge et met en file
//	todown json status                           file + avancement en direct
//	todown json remove <hash>                    retire un film de la liste todown
//	todown json pause|resume <hash>              pause / reprise d'un téléchargement
//	todown json pause-all|resume-all             pause / reprise de tout
//	todown json delete <hash> [data]             retire un téléchargement (voir delete-many)
//	todown json delete-many <hash>...            retire des téléchargements: ceux en cours
//	                                             sont arrêtés et leurs fichiers partiels
//	                                             effacés, le .mkv d'un film terminé reste
//	todown json list-import <lien> [dossier]     télécharge une liste en arrière-plan
//	todown json films-dir [dossier]              dossier des films
//	todown json missing | missing-clear          films de listes non téléchargés
//	todown json missing-remove <lien/slug>...    en oublie certains
//
// Every command prints one JSON object on stdout. On failure it prints
// {"error": "..."} and exits with status 1.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/abroudoux/todown/internal/core"
)

func jsonCmd(args []string) int {
	if len(args) == 0 {
		return jsonFail(errors.New("usage: todown json resolve|add|status|remove"))
	}
	// Adding and removing need the engine; with the embedded one, the
	// background watcher hosts it and completes them.
	start := args[0] == "add"
	c, done, err := openCore(false, start)
	if err != nil {
		return jsonFail(err)
	}
	defer done()

	var out any
	switch args[0] {
	case "resolve":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json resolve <lien>"))
		}
		out, err = c.Resolve(args[1])
	case "add":
		// A trailing "seed" from older apps is ignored: todown never seeds.
		if len(args) != 3 && !(len(args) == 4 && args[3] == "seed") {
			return jsonFail(errors.New("usage: todown json add <lien> <hash>"))
		}
		out, err = c.Add(args[1], args[2])
		if err == nil {
			err = startWatcher()
		}
	case "status":
		var s core.APIStatus
		s, err = c.Status()
		if err == nil {
			s.Agent = agentInstalled()
			s.SubtitlesReady = s.SubtitlesReady || s.Agent
		}
		out = s
	case "pause-all", "resume-all":
		err = c.PauseAll(args[0] == "pause-all")
		if err == nil && c.Engine() == nil {
			err = startWatcher() // the host applies it
		}
		out = map[string]bool{"ok": err == nil}
	case "list-import":
		// Downloads every film of a list, in the background.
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
			err = c.SetFilmsDir(args[1])
		}
		out = map[string]string{"films_dir": c.FilmsDir()}
	case "missing":
		out, err = c.Missing()
	case "missing-clear":
		err = c.ClearMissing()
		out = map[string]bool{"ok": err == nil}
	case "missing-remove":
		// todown json missing-remove <url/slug>...: forgets films not downloaded
		err = c.RemoveMissing(args[1:]...)
		out = map[string]bool{"ok": err == nil}
	case "remove":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json remove <hash>"))
		}
		err = c.Forget(args[1])
		out = map[string]bool{"ok": err == nil}
	case "pause", "resume":
		if len(args) != 2 {
			return jsonFail(fmt.Errorf("usage: todown json %s <hash>", args[0]))
		}
		err = c.Pause(args[1], args[0] == "pause")
		out = map[string]bool{"ok": err == nil}
	case "delete":
		// todown json delete <hash> [data]: "data" is accepted for older
		// apps; a download's own files are always erased, a finished mkv never.
		if len(args) < 2 || len(args) > 3 {
			return jsonFail(errors.New("usage: todown json delete <hash> [data]"))
		}
		r := c.Delete(args[1])
		if len(r.Errors) > 0 {
			err = errors.New(r.Errors[0])
		}
		out = map[string]bool{"ok": err == nil}
		deleted(c, r)
	case "delete-many":
		r := c.Delete(args[1:]...)
		out = r
		deleted(c, r)
	default:
		err = fmt.Errorf("commande inconnue: %s", args[0])
	}
	if err != nil {
		return jsonFail(err)
	}
	json.NewEncoder(os.Stdout).Encode(out)
	return 0
}

// deleted starts the watcher when removals are left to the host.
func deleted(c *core.Core, r core.DeleteResult) {
	if c.Engine() == nil && r.Deleted > 0 {
		_ = startWatcher()
	}
}

func jsonFail(err error) int {
	json.NewEncoder(os.Stdout).Encode(map[string]string{"error": firstLine(err)})
	return 1
}
