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
// Every command is answered by the host process (todown __serve, started
// when needed) and prints its JSON answer on stdout, byte for byte. On
// failure it prints {"error": "..."} and exits with status 1.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/abroudoux/todown/internal/client"
)

func jsonCmd(args []string) int {
	if len(args) == 0 {
		return jsonFail(errors.New("usage: todown json resolve|add|status|remove"))
	}
	method, route := "POST", args[0]
	var in any
	switch args[0] {
	case "resolve":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json resolve <lien>"))
		}
		in = map[string]string{"link": args[1]}
	case "add":
		// A trailing "seed" from older apps is ignored: todown never seeds.
		if len(args) != 3 && !(len(args) == 4 && args[3] == "seed") {
			return jsonFail(errors.New("usage: todown json add <lien> <hash>"))
		}
		if err := ensureEngine(); err != nil {
			return jsonFail(err)
		}
		in = map[string]string{"link": args[1], "hash": args[2]}
	case "status", "missing":
		method = "GET"
	case "pause-all", "resume-all", "missing-clear":
	case "list-import":
		// Downloads every film of a list, in the background.
		if len(args) != 2 && len(args) != 3 {
			return jsonFail(errors.New("usage: todown json list-import <lien-de-liste> [dossier]"))
		}
		parent := ""
		if len(args) == 3 {
			parent = args[2]
		}
		if err := ensureEngine(); err != nil {
			return jsonFail(err)
		}
		in = map[string]string{"link": args[1], "parent": parent}
	case "films-dir":
		// todown json films-dir [dossier]: get or set the default folder
		if len(args) >= 2 {
			in = map[string]string{"dir": args[1]}
		} else {
			method = "GET"
		}
	case "missing-remove":
		// todown json missing-remove <url/slug>...: forgets films not downloaded
		in = map[string][]string{"ids": args[1:]}
	case "remove":
		if len(args) != 2 {
			return jsonFail(errors.New("usage: todown json remove <hash>"))
		}
		in = map[string]string{"hash": args[1]}
	case "pause", "resume":
		if len(args) != 2 {
			return jsonFail(fmt.Errorf("usage: todown json %s <hash>", args[0]))
		}
		in = map[string]string{"hash": args[1]}
	case "delete":
		// todown json delete <hash> [data]: "data" is accepted for older
		// apps; a download's own files are always erased, a finished mkv never.
		if len(args) < 2 || len(args) > 3 {
			return jsonFail(errors.New("usage: todown json delete <hash> [data]"))
		}
		in = map[string]string{"hash": args[1]}
	case "delete-many":
		in = map[string][]string{"hashes": args[1:]}
	default:
		return jsonFail(fmt.Errorf("commande inconnue: %s", args[0]))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cl, err := client.Connect(ctx)
	if err != nil {
		return jsonFail(err)
	}
	out, err := cl.Call(ctx, method, route, in)
	if err != nil {
		return jsonFail(err)
	}
	os.Stdout.Write(out)
	return 0
}

func jsonFail(err error) int {
	json.NewEncoder(os.Stdout).Encode(map[string]string{"error": firstLine(err)})
	return 1
}
