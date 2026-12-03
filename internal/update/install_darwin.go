package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Install replaces the todown.app bundle holding exe with the one in the
// downloaded .dmg and returns the function that opens the new version. The
// new bundle is copied next to the old one first; the old one is only moved
// aside once the copy is complete, and put back if the swap fails.
// relaunch opens the new version once this process has exited: the caller
// must quit right after calling it.
func Install(downloaded, exe string) (func() error, error) {
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	bundle := Target(exe)
	if !strings.HasSuffix(bundle, ".app") {
		return nil, fmt.Errorf("todown ne tourne pas depuis une app (%s)", exe)
	}
	parent := filepath.Dir(bundle)
	if err := writable(parent); err != nil {
		return nil, err
	}
	staged := filepath.Join(parent, ".todown-update.app")
	if err := stage(downloaded, staged); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	old := filepath.Join(parent, ".todown-old.app")
	_ = os.RemoveAll(old)
	if err := rename(bundle, old); err != nil {
		_ = os.RemoveAll(staged)
		return nil, fmt.Errorf("remplacement de l'app impossible : %w", err)
	}
	if err := rename(staged, bundle); err != nil {
		_ = os.Rename(old, bundle)
		_ = os.RemoveAll(staged)
		return nil, fmt.Errorf("remplacement de l'app impossible : %w", err)
	}
	_ = os.RemoveAll(old)
	_ = os.Remove(downloaded)
	return func() error { return startRelaunch(bundle) }, nil
}

// stage mounts the .dmg and copies its todown.app to staged. The image is
// always detached once mounted.
func stage(dmg, staged string) error {
	mnt, err := os.MkdirTemp("", "todown-dmg-")
	if err != nil {
		return err
	}
	defer os.Remove(mnt)
	if err := run("hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mnt, dmg); err != nil {
		return fmt.Errorf("ouverture de la nouvelle version impossible : %w", err)
	}
	_ = os.RemoveAll(staged)
	err = run("ditto", filepath.Join(mnt, "todown.app"), staged)
	_ = run("hdiutil", "detach", mnt)
	if err != nil {
		return fmt.Errorf("copie de la nouvelle version impossible : %w", err)
	}
	if fi, err := os.Stat(filepath.Join(staged, "Contents", "MacOS", "todown")); err != nil || fi.IsDir() {
		return fmt.Errorf("la nouvelle version est incomplète")
	}
	return nil
}

// relaunchCmd waits in its own process group for pid to exit, then opens a
// new instance of the bundle.
func relaunchCmd(pid int, bundle string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", waitThen+`open -n "$2"`, "sh", strconv.Itoa(pid), bundle)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
