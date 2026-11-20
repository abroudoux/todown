//go:build !windows

package main

import (
	"runtime"
	"testing"
)

func TestRevealCommand(t *testing.T) {
	p := "/Users/marie/films/Faces (1968)/Faces (1968) - 1h57.mkv"
	cmd := revealCommand(p)
	want := []string{"open", "-R", p}
	if runtime.GOOS != "darwin" {
		want = []string{"xdg-open", "/Users/marie/films/Faces (1968)"}
	}
	if len(cmd.Args) != len(want) || cmd.Args[len(want)-1] != want[len(want)-1] {
		t.Fatalf("commande: %q", cmd.Args)
	}
}
