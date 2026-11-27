package proc

import (
	"os/exec"
	"testing"
)

func TestHideKeepsCommand(t *testing.T) {
	c := exec.Command("ffmpeg", "-version")
	if Hide(c) != c {
		t.Fatal("Hide doit rendre la même commande")
	}
}
