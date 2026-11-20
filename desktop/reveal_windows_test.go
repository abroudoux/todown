//go:build windows

package main

import "testing"

// The Explorer needs /select,"<path>" as is: Go's own quoting of a path
// with spaces breaks it.
func TestRevealCommandKeepsSpaces(t *testing.T) {
	p := `C:\Users\marie\Films\Faces (1968)\Faces (1968) - 1h57.mkv`
	if got := revealCommand(p).SysProcAttr.CmdLine; got != `explorer /select,"`+p+`"` {
		t.Fatalf("ligne: %s", got)
	}
}
