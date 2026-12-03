package uninstall

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/core"
)

type fakeHost struct {
	statuses []core.APIStatus // returned in turn; the last one repeats
	calls    int
	deleted  []string
	delRes   core.DeleteResult
	shutdown int
	// statusCallsAtShutdown records how many Status calls had happened.
	statusAtShutdown int
}

func (f *fakeHost) Status(ctx context.Context) (core.APIStatus, error) {
	i := f.calls
	if i >= len(f.statuses) {
		i = len(f.statuses) - 1
	}
	f.calls++
	return f.statuses[i], nil
}

func (f *fakeHost) Delete(ctx context.Context, hashes ...string) (core.DeleteResult, error) {
	f.deleted = append(f.deleted, hashes...)
	return f.delRes, nil
}

func (f *fakeHost) Shutdown(ctx context.Context) error {
	f.shutdown++
	f.statusAtShutdown = f.calls
	return nil
}

func row(hash, state, job string) core.APIDownload {
	d := core.APIDownload{Hash: hash, State: state}
	if job != "" {
		d.Job = &core.APIJobInfo{State: job}
	}
	return d
}

func fast(t *testing.T) {
	oldI, oldT := StopPoll, StopLimit
	StopPoll, StopLimit = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { StopPoll, StopLimit = oldI, oldT })
}

func TestStopDownloadsDeletesUnfinished(t *testing.T) {
	fast(t)
	f := &fakeHost{statuses: []core.APIStatus{
		{Downloads: []core.APIDownload{row("dl", "downloading", "pending"), row("ok", "finished", "done"), row("p", "paused", "pending")}},
		{Downloads: []core.APIDownload{row("ok", "finished", "done")}},
	}}
	if err := StopDownloads(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if want := []string{"dl", "p"}; !reflect.DeepEqual(f.deleted, want) {
		t.Fatalf("deleted = %v, want %v", f.deleted, want)
	}
	if f.shutdown != 1 {
		t.Fatalf("shutdown = %d", f.shutdown)
	}
}

func TestStopDownloadsWaitsForRemoval(t *testing.T) {
	fast(t)
	still := core.APIStatus{Downloads: []core.APIDownload{row("dl", "downloading", "pending")}}
	f := &fakeHost{statuses: []core.APIStatus{still, still, still, {}}}
	if err := StopDownloads(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	// 1 initial read + 2 reads still listing the film + 1 empty read.
	if f.statusAtShutdown != 4 || f.shutdown != 1 {
		t.Fatalf("status reads before shutdown = %d, shutdown = %d", f.statusAtShutdown, f.shutdown)
	}
}

func TestStopDownloadsRefusesDuringConversion(t *testing.T) {
	fast(t)
	f := &fakeHost{statuses: []core.APIStatus{{Downloads: []core.APIDownload{
		row("a", "downloading", "pending"), row("c", "finished", "processing")}}}}
	err := StopDownloads(context.Background(), f)
	if err == nil || !strings.Contains(err.Error(), "conversion") {
		t.Fatalf("err = %v", err)
	}
	if len(f.deleted) != 0 || f.shutdown != 0 {
		t.Fatalf("deleted = %v, shutdown = %d", f.deleted, f.shutdown)
	}
}

func TestStopDownloadsTimesOut(t *testing.T) {
	fast(t)
	still := core.APIStatus{Downloads: []core.APIDownload{row("dl", "downloading", "pending")}}
	f := &fakeHost{statuses: []core.APIStatus{still}}
	err := StopDownloads(context.Background(), f)
	if err == nil || !strings.Contains(err.Error(), "à temps") || f.shutdown != 0 {
		t.Fatalf("err = %v, shutdown = %d", err, f.shutdown)
	}
}

func TestStopDownloadsDeleteErrors(t *testing.T) {
	fast(t)
	f := &fakeHost{
		statuses: []core.APIStatus{{Downloads: []core.APIDownload{row("dl", "downloading", "pending")}}},
		delRes:   core.DeleteResult{Errors: []string{"boom"}},
	}
	err := StopDownloads(context.Background(), f)
	if err == nil || err.Error() != "boom" || f.shutdown != 0 {
		t.Fatalf("err = %v, shutdown = %d", err, f.shutdown)
	}
}
