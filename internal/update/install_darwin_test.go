package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// fakeBundle creates <dir>/todown.app whose binary holds content.
func fakeBundle(t *testing.T, dir, content string) string {
	t.Helper()
	bin := filepath.Join(dir, "todown.app", "Contents", "MacOS", "todown")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// fakeRun replaces hdiutil (attach mounts a bundle holding "nouveau") and
// runs ditto for real unless dittoErr is set.
func fakeRun(t *testing.T, dittoErr error) *[]string {
	t.Helper()
	var calls []string
	old := run
	run = func(name string, args ...string) error {
		calls = append(calls, name+" "+args[0])
		switch {
		case name == "hdiutil" && args[0] == "attach":
			for i, a := range args {
				if a == "-mountpoint" {
					fakeBundle(t, args[i+1], "nouveau")
				}
			}
			return nil
		case name == "hdiutil":
			return nil
		case name == "ditto":
			if dittoErr != nil {
				return dittoErr
			}
			return exec.Command("ditto", args...).Run()
		}
		t.Errorf("unexpected command %s %v", name, args)
		return nil
	}
	t.Cleanup(func() { run = old })
	return &calls
}

func TestInstallDarwinSwapsBundle(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	apps := filepath.Join(tmp, "Apps")
	exe := fakeBundle(t, apps, "ancien")
	dmg := filepath.Join(tmp, "todown.dmg")
	if err := os.WriteFile(dmg, []byte("dmg"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := fakeRun(t, nil)
	relaunch, err := Install(dmg, exe)
	if err != nil {
		t.Fatal(err)
	}
	if relaunch == nil {
		t.Fatal("relaunch is nil")
	}
	if b, _ := os.ReadFile(exe); string(b) != "nouveau" {
		t.Errorf("binary = %q", b)
	}
	for _, n := range []string{".todown-old.app", ".todown-update.app"} {
		if _, err := os.Stat(filepath.Join(apps, n)); !os.IsNotExist(err) {
			t.Errorf("%s must not remain", n)
		}
	}
	if c := *calls; len(c) != 3 || c[2] != "hdiutil detach" {
		t.Errorf("calls = %v", c)
	}
}

func TestInstallDarwinKeepsOldAppOnCopyFailure(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	apps := filepath.Join(tmp, "Apps")
	exe := fakeBundle(t, apps, "ancien")
	calls := fakeRun(t, errors.New("ditto: plus de place"))
	if _, err := Install(filepath.Join(tmp, "todown.dmg"), exe); err == nil {
		t.Fatal("want an error")
	}
	if b, _ := os.ReadFile(exe); string(b) != "ancien" {
		t.Errorf("binary = %q", b)
	}
	if _, err := os.Stat(filepath.Join(apps, ".todown-update.app")); !os.IsNotExist(err) {
		t.Error(".todown-update.app must not remain")
	}
	if c := *calls; len(c) != 3 || c[2] != "hdiutil detach" {
		t.Errorf("detach must run even after a failure: %v", c)
	}
}

func TestInstallDarwinNotWritable(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	apps := filepath.Join(tmp, "Apps")
	exe := fakeBundle(t, apps, "ancien")
	if err := os.Chmod(apps, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(apps, 0o755) })
	calls := fakeRun(t, nil)
	if _, err := Install(filepath.Join(tmp, "todown.dmg"), exe); !errors.Is(err, ErrNotWritable) {
		t.Fatalf("err = %v, want ErrNotWritable", err)
	}
	if len(*calls) != 0 {
		t.Errorf("nothing must run: %v", *calls)
	}
}

func TestCleanOldDarwin(t *testing.T) {
	isolate(t)
	apps := filepath.Join(t.TempDir(), "Apps")
	exe := fakeBundle(t, apps, "nouveau")
	old := filepath.Join(apps, ".todown-old.app", "Contents")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	CleanOld(exe)
	if _, err := os.Stat(filepath.Join(apps, ".todown-old.app")); !os.IsNotExist(err) {
		t.Error("CleanOld must remove .todown-old.app")
	}
	if _, err := os.Stat(exe); err != nil {
		t.Error("CleanOld must keep the app")
	}
}

func TestInstallDarwinRestoresOldAppWhenSwapFails(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	apps := filepath.Join(tmp, "Apps")
	exe := fakeBundle(t, apps, "ancien")
	fakeRun(t, nil)
	old := rename
	rename = func(from, to string) error {
		if filepath.Base(from) == ".todown-update.app" {
			return errors.New("interrompu")
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { rename = old })
	if _, err := Install(filepath.Join(tmp, "todown.dmg"), exe); err == nil {
		t.Fatal("want an error")
	}
	if b, _ := os.ReadFile(exe); string(b) != "ancien" {
		t.Errorf("binary = %q", b)
	}
	for _, n := range []string{".todown-old.app", ".todown-update.app"} {
		if _, err := os.Stat(filepath.Join(apps, n)); !os.IsNotExist(err) {
			t.Errorf("%s must not remain", n)
		}
	}
}
