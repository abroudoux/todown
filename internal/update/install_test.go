package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// serveRelease serves the asset and SHA256SUMS, returning the release.
func serveRelease(t *testing.T, name string, content []byte, sums string) Release {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(content) })
	mux.HandleFunc("/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(sums)) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return Release{
		Version: "0.2.0",
		Asset:   Asset{Name: name, URL: srv.URL + "/" + name, Size: int64(len(content))},
		SumsURL: srv.URL + "/SHA256SUMS",
	}
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestDownloadVerifiesSum(t *testing.T) {
	isolate(t)
	content := []byte("le nouveau todown")
	r := serveRelease(t, "todown.dmg", content, fmt.Sprintf("%s  todown.exe\n%s  todown.dmg\n", sum([]byte("x")), sum(content)))
	dir := t.TempDir()
	var gotTotal, gotDone int64
	p, err := Download(context.Background(), http.DefaultClient, r, dir, func(done, total int64) { gotDone, gotTotal = done, total })
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != string(content) {
		t.Fatalf("content = %q, %v", b, err)
	}
	if filepath.Dir(p) != dir || filepath.Base(p) != "todown.dmg" {
		t.Errorf("path = %q", p)
	}
	if gotTotal != int64(len(content)) || gotDone != gotTotal {
		t.Errorf("progress = %d/%d, want %d", gotDone, gotTotal, len(content))
	}
}

func TestDownloadRejectsMissingOrWrongSum(t *testing.T) {
	isolate(t)
	content := []byte("le nouveau todown")
	for name, sums := range map[string]string{
		"wrong":   sum([]byte("autre chose")) + "  todown.dmg\n",
		"missing": sum(content) + "  todown.exe\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := serveRelease(t, "todown.dmg", content, sums)
			dir := t.TempDir()
			_, err := Download(context.Background(), http.DefaultClient, r, dir, nil)
			if !errors.Is(err, ErrBadSum) {
				t.Fatalf("err = %v, want ErrBadSum", err)
			}
			if es, _ := os.ReadDir(dir); len(es) != 0 {
				t.Errorf("dir not empty: %v", es)
			}
		})
	}
}

func withGOOS(t *testing.T, os string) {
	t.Helper()
	old := goos
	goos = os
	t.Cleanup(func() { goos = old })
}

func TestInstallRenameSwapsBinary(t *testing.T) {
	isolate(t)
	for _, sys := range []string{"windows", "linux"} {
		t.Run(sys, func(t *testing.T) {
			withGOOS(t, sys)
			dir := t.TempDir()
			exe := filepath.Join(dir, "todown.exe")
			newPath := filepath.Join(t.TempDir(), "download")
			if err := os.WriteFile(exe, []byte("ancien"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(newPath, []byte("nouveau"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := swapFile(newPath, exe); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(exe); string(b) != "nouveau" {
				t.Errorf("exe = %q", b)
			}
			if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
				t.Error(".new must not remain")
			}
			_, oldErr := os.Stat(exe + ".old")
			if sys == "windows" {
				if oldErr != nil {
					t.Fatal(".old must remain until CleanOld")
				}
				CleanOld(exe)
				if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
					t.Error("CleanOld must remove .old")
				}
			} else {
				if !os.IsNotExist(oldErr) {
					t.Error("no .old on linux")
				}
				if fi, err := os.Stat(exe); err != nil || fi.Mode().Perm() != 0o755 {
					t.Errorf("mode = %v, %v", fi.Mode(), err)
				}
			}
		})
	}
}

func TestRelaunchWaitsForCurrentProcess(t *testing.T) {
	isolate(t)
	if AssetName(runtime.GOOS, runtime.GOARCH) == "" {
		t.Skip("no update on this system")
	}
	target := filepath.Join(t.TempDir(), "todown.app")
	cmd := relaunchCmd(4242, target)
	args := strings.Join(cmd.Args, " ")
	if !strings.Contains(args, "4242") || !strings.Contains(args, target) {
		t.Errorf("args = %q, want pid and target", args)
	}
	if runtime.GOOS == "darwin" && !strings.Contains(args, "open -n") {
		t.Errorf("args = %q, want open -n", args)
	}
	if cmd.SysProcAttr == nil {
		t.Error("the waiter must be detached from the current process")
	}
}
