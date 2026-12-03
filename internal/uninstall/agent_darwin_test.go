package uninstall

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRemovesAgents(t *testing.T) {
	home := isolate(t)
	exe := fakeExe(t, home)
	var calls []string
	launchctl = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", "com.todown.watcher.plist")
	touch(t, plist)
	if !labels(Plan(exe))["Agent de relance"] {
		t.Fatal("Plan ne liste pas l'agent")
	}
	if errs := Run(exe); len(errs) != 0 {
		t.Fatalf("Run : %v", errs)
	}
	if exists(plist) {
		t.Error("le plist de l'agent existe encore")
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "bootout gui/") || !strings.HasSuffix(calls[0], "/com.todown.watcher") {
		t.Errorf("launchctl = %q", calls)
	}
}
