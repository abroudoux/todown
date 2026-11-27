package devbuild

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestFingerprintFollowsChanges(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "un")

	fp := func() string {
		t.Helper()
		f, err := Fingerprint(dir)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	base := fp()
	if fp() != base {
		t.Fatal("empreinte instable")
	}
	os.MkdirAll(filepath.Join(dir, "build"), 0o755)
	os.WriteFile(filepath.Join(dir, "build", "todown.exe"), []byte("x"), 0o644)
	if fp() != base {
		t.Fatal("un fichier ignoré change l'empreinte")
	}
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a // modifié\n"), 0o644)
	edited := fp()
	if edited == base {
		t.Fatal("modification non vue")
	}
	os.WriteFile(filepath.Join(dir, "b.go"), []byte("package a\n"), 0o644)
	if fp() == edited {
		t.Fatal("nouveau fichier non vu")
	}
}

func TestSourceDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	if SourceDir() != "" {
		t.Fatal("source sans fichier")
	}
	src := t.TempDir()
	if err := SetSourceDir(src); err != nil {
		t.Fatal(err)
	}
	if SourceDir() != "" {
		t.Fatal("dossier sans scripts/build.sh accepté")
	}
	os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
	os.WriteFile(filepath.Join(src, "scripts", "build.sh"), nil, 0o755)
	if SourceDir() != src {
		t.Fatalf("SourceDir = %q", SourceDir())
	}
}
