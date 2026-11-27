// Command third-party-notices writes THIRD_PARTY_NOTICES.txt: the licences of
// the Go modules compiled into todown (the CLI and host, ./cmd/todown) and
// into the desktop app (desktop/), for every platform released, plus the
// tools todown downloads (ffmpeg, LGPL) and the JavaScript bundled with the
// app.
//
// The licence texts are read from the module cache, so the modules must be
// downloaded (go mod download, in the root and in desktop/).
//
// Usage, from the root of the repository:
//
//	go run ./scripts/third-party-notices > THIRD_PARTY_NOTICES.txt
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// target is one build of todown that ships to users.
type target struct {
	dir, pkg, goos, goarch, cgo, tags string
}

var targets = []target{
	{".", "./cmd/todown", "darwin", "arm64", "0", ""},
	{".", "./cmd/todown", "darwin", "amd64", "0", ""},
	{".", "./cmd/todown", "windows", "amd64", "0", ""},
	{".", "./cmd/todown", "linux", "amd64", "0", ""},
	{".", "./cmd/todown", "linux", "arm64", "0", ""},
	{"desktop", ".", "darwin", "arm64", "1", "production"},
	{"desktop", ".", "windows", "amd64", "0", "production"},
	{"desktop", ".", "linux", "amd64", "1", "production,gtk3"},
}

// module is a dependency, as `go list -deps -json` reports it.
type module struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *module
}

func main() {
	if err := run(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "third-party-notices:", err)
		os.Exit(1)
	}
}

func run(w io.Writer) error {
	mods := map[string]module{}
	for _, t := range targets {
		found, err := listModules(t)
		if err != nil {
			return err
		}
		for _, m := range found {
			mods[m.Path+" "+m.Version] = m // the root and desktop/ may differ
		}
	}
	keys := make([]string, 0, len(mods))
	for k := range mods {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var entries []entry
	goroot := runtime.GOROOT()
	if out, err := exec.Command("go", "env", "GOROOT").Output(); err == nil {
		goroot = strings.TrimSpace(string(out))
	}
	std, err := os.ReadFile(filepath.Join(goroot, "LICENSE"))
	if err != nil {
		return fmt.Errorf("licence de Go : %w", err)
	}
	entries = append(entries, entry{name: "Go (bibliothèque standard et runtime)", text: string(std)})
	for _, p := range keys {
		m := mods[p]
		text, err := licenceOf(m.Dir)
		if err != nil {
			// Listed anyway, to be checked by hand.
			fmt.Fprintf(os.Stderr, "attention : %s : %v\n", p, err)
			text = noLicence
		}
		entries = append(entries, entry{name: p, text: text})
	}
	// The runtime of Wails for the web page, bundled by Vite. Its npm package
	// ships no licence file; package.json says MIT, like Wails.
	entries = append(entries, entry{
		name:    "@wailsio/runtime (JavaScript, inclus dans l'app)",
		licence: "MIT",
		text:    "MIT (package.json du paquet npm), comme Wails : voir github.com/wailsapp/wails/v3.\n",
	})

	return write(w, entries)
}

// listModules lists the modules compiled into a target, without the main
// module and the modules replaced by a local folder (todown itself).
func listModules(t target) ([]module, error) {
	args := []string{"list", "-deps", "-json=Module"}
	if t.tags != "" {
		args = append(args, "-tags", t.tags)
	}
	args = append(args, t.pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = t.dir
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED="+t.cgo, "GOFLAGS=-mod=mod")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list (%s/%s, %s) : %w", t.goos, t.goarch, t.dir, err)
	}
	var mods []module
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p struct{ Module *module }
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		m := p.Module
		if m == nil || m.Main {
			continue
		}
		if m.Replace != nil {
			if m.Replace.Version == "" {
				continue // a local folder: todown itself, for desktop/
			}
			m.Dir = m.Replace.Dir
		}
		if m.Dir == "" {
			return nil, fmt.Errorf("%s %s n'est pas téléchargé (go mod download)", m.Path, m.Version)
		}
		mods = append(mods, *m)
	}
	return mods, nil
}

// licenceFiles are the names of licence files, by preference.
var licenceFiles = []string{
	"LICENSE", "LICENSE.md", "LICENSE.txt", "LICENCE", "LICENCE.md", "LICENCE.txt",
	"COPYING", "COPYING.md", "COPYING.txt", "License", "license", "license.md", "LICENSE-MIT", "UNLICENSE",
}

// licenceOf reads the licence text of a module folder.
func licenceOf(dir string) (string, error) {
	for _, f := range licenceFiles {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("aucun fichier de licence dans %s", dir)
}

// classify names a licence from its text (SPDX identifiers).
func classify(text string) string {
	t := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	switch {
	// Before the GNU licences: the MPL names them (secondary licenses).
	case strings.Contains(t, "mozilla public license") && strings.Contains(t, "2.0"):
		return "MPL-2.0"
	case strings.Contains(t, "gnu lesser general public license"):
		return "LGPL"
	case strings.Contains(t, "gnu general public license"):
		return "GPL"
	case strings.Contains(t, "apache license") && strings.Contains(t, "version 2.0"):
		return "Apache-2.0"
	case strings.Contains(t, "permission is hereby granted, free of charge"):
		return "MIT"
	case strings.Contains(t, "redistribution and use in source and binary forms"):
		if strings.Contains(t, "neither the name") || strings.Contains(t, "names of its contributors") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	case strings.Contains(t, "permission to use, copy, modify, and/or distribute"),
		strings.Contains(t, "permission to use, copy, modify, and distribute"):
		return "ISC"
	case strings.Contains(t, "free and unencumbered software released into the public domain"):
		return "Unlicense"
	case strings.Contains(t, "creative commons") && strings.Contains(t, "cc0"):
		return "CC0-1.0"
	case strings.Contains(t, "aucun fichier de licence"):
		return "aucune licence fournie"
	}
	return "voir le texte"
}

// noLicence stands for the text of a module that ships no licence file.
const noLicence = "Le module ne contient aucun fichier de licence.\n"

// entry is one component; licence overrides the name found from the text.
type entry struct{ name, licence, text string }

const header = `NOTICES DES COMPOSANTS TIERS DE TODOWN
=======================================

Ce fichier est généré par scripts/third-party-notices (go run
./scripts/third-party-notices > THIRD_PARTY_NOTICES.txt). Ne pas le modifier
à la main.

todown (le CLI et l'app) est compilé avec les composants ci-dessous. Leurs
licences sont reproduites à la fin de ce fichier.


Outils téléchargés par todown (non inclus dans l'app)
-----------------------------------------------------

Au premier lancement, todown télécharge ffmpeg et ffprobe (version 7.1) depuis
les releases « tools-ffmpeg-7.1 » du dépôt de todown, puis les range dans son
dossier de données. Ce sont des programmes séparés : todown les lance, il ne
les inclut pas.

- FFmpeg 7.1, sous licence GNU LGPL version 2.1 ou ultérieure. Il est construit
  sans aucune option GPL ni « nonfree » par scripts/build-ffmpeg.sh (le dépôt
  de todown contient le script et sa configuration exacte).
  Code source : https://ffmpeg.org/releases/ffmpeg-7.1.tar.xz
  Licence : https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html
- GNU libiconv (dans ffmpeg pour Windows uniquement, lié statiquement), sous
  licence GNU LGPL version 2.1 ou ultérieure.
  Code source : https://ftp.gnu.org/pub/gnu/libiconv/
  (version de MSYS2, paquet mingw-w64-x86_64-libiconv :
  https://packages.msys2.org/base/mingw-w64-libiconv)

Comme le permet la LGPL, tu peux remplacer ces programmes par ta propre
version : ils se trouvent dans le dossier « tools » des données de todown
(voir docs/installation.md).


Composants compilés dans todown
-------------------------------

`

func write(w io.Writer, entries []entry) error {
	var b strings.Builder
	b.WriteString(header)
	for _, e := range entries {
		licence := e.licence
		if licence == "" {
			licence = classify(e.text)
		}
		fmt.Fprintf(&b, "- %s : %s\n", e.name, licence)
	}
	b.WriteString("\n\nTextes des licences\n-------------------\n")
	seen := map[string]string{}
	for _, e := range entries {
		fmt.Fprintf(&b, "\n\n=== %s ===\n\n", e.name)
		key := strings.TrimSpace(e.text)
		if first, ok := seen[key]; ok {
			fmt.Fprintf(&b, "Même texte que %s.\n", first)
			continue
		}
		seen[key] = e.name
		b.WriteString(strings.TrimRight(e.text, "\n") + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
