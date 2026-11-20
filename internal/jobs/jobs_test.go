package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("TODOWN_STATE_DIR", t.TempDir())
}

func get(t *testing.T, hash string) Job {
	t.Helper()
	l, err := List()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range l {
		if j.Hash == hash {
			return j
		}
	}
	t.Fatalf("job %s absent", hash)
	return Job{}
}

func TestWaitThenSetClearsRetryAt(t *testing.T) {
	isolate(t)
	if err := Add(Job{Hash: "ABC", Title: "Faces", Source: "magnet:?xt=urn:btih:abc", DownloadDir: "/d"}); err != nil {
		t.Fatal(err)
	}
	Set("abc", Running, "")
	at := time.Now().Add(time.Hour).Round(time.Second)
	if err := Wait("abc", at, "quota atteint"); err != nil {
		t.Fatal(err)
	}
	j := get(t, "abc")
	if j.State != Pending || !j.RetryAt.Equal(at) || j.Error != "quota atteint" {
		t.Fatalf("après Wait: %+v", j)
	}
	if j.Source != "magnet:?xt=urn:btih:abc" || j.DownloadDir != "/d" {
		t.Fatalf("source perdue: %+v", j)
	}
	Set("abc", Running, "")
	if j := get(t, "abc"); !j.RetryAt.IsZero() || j.Error != "" {
		t.Fatalf("Set doit effacer l'attente: %+v", j)
	}
}

func TestWatcherLockWritesPidAside(t *testing.T) {
	isolate(t)
	release, ok, err := TryLockWatcher()
	if err != nil || !ok {
		t.Fatalf("TryLockWatcher = %v, %v", ok, err)
	}
	data, err := os.ReadFile(filepath.Join(Dir(), "watcher.pid"))
	if err != nil || strings.TrimSpace(string(data)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("pid = %q, %v", data, err)
	}
	if _, ok, _ := TryLockWatcher(); ok {
		t.Fatal("second verrou obtenu")
	}
	release()
	if _, err := os.Stat(filepath.Join(Dir(), "watcher.pid")); !os.IsNotExist(err) {
		t.Fatalf("watcher.pid laissé: %v", err)
	}
	release2, ok, err := TryLockWatcher()
	if err != nil || !ok {
		t.Fatalf("verrou non repris: %v, %v", ok, err)
	}
	release2()
}

func TestClaimIsCompareAndSet(t *testing.T) {
	isolate(t)
	Add(Job{Hash: "abc", Title: "Faces"})
	pendingOnly := func(j Job) bool { return j.State == Pending }
	j, ok, err := Claim("ABC", pendingOnly, func(j *Job) { j.State = Running })
	if err != nil || !ok || j.State != Running {
		t.Fatalf("Claim = %+v, %v, %v", j, ok, err)
	}
	if _, ok, _ := Claim("abc", pendingOnly, func(j *Job) { j.State = Removing }); ok {
		t.Fatal("Claim appliqué alors que l'état ne correspond plus")
	}
	if get(t, "abc").State != Running {
		t.Fatal("état modifié malgré le refus")
	}
	if _, ok, _ := Claim("absent", func(Job) bool { return true }, func(*Job) {}); ok {
		t.Fatal("Claim sur un job absent")
	}
}
