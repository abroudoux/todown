package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/migrate"
)

func TestMigrationShownWhileRunningThenWarnings(t *testing.T) {
	release := make(chan struct{})
	told := make(chan struct{})
	m := newMigration(func(logf func(string, ...any), progress func(string)) (migrate.Result, error) {
		progress(migrate.StoppingMessage)
		close(told)
		<-release
		return migrate.Result{Warnings: []string{migrate.ConflictWarning("/old", "/new")}}, nil
	})
	m.start()
	<-told
	if v := m.view(); !v.Running || v.Message != migrate.StoppingMessage {
		t.Fatalf("pendant: %+v", v)
	}
	// The host waits for the migration.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := m.wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait = %v", err)
	}
	close(release)
	if err := m.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := m.view()
	if v.Running || v.Message != "" || len(v.Warnings) != 1 || !strings.Contains(v.Warnings[0], "rien n'a été repris") {
		t.Fatalf("après: %+v", v)
	}
}

func TestMigrationErrorStopsTheHost(t *testing.T) {
	m := newMigration(func(func(string, ...any), func(string)) (migrate.Result, error) {
		return migrate.Result{}, migrate.ErrLegacyRunning
	})
	m.start()
	h := &sharedHost{before: m.wait}
	_, err := h.get(context.Background())
	if !errors.Is(err, migrate.ErrLegacyRunning) || !strings.Contains(err.Error(), "migration de l'ancienne installation") {
		t.Fatalf("err = %v", err)
	}
}

func TestHeldHostIsNotReached(t *testing.T) {
	h := &sharedHost{}
	h.hold(true)
	if _, err := h.get(context.Background()); !errors.Is(err, errUninstalling) {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusCarriesMigrationNotices(t *testing.T) {
	s, _ := newTodown(newFakeCore())
	if v, err := s.Status(context.Background()); err != nil || v.Notices == nil || len(v.Notices) != 0 {
		t.Fatalf("sans migration: %+v %v", v.Notices, err)
	}
	m := newMigration(func(func(string, ...any), func(string)) (migrate.Result, error) {
		return migrate.Result{Warnings: []string{migrate.ConflictWarning("/old", "/new")}}, nil
	})
	m.start()
	m.wait(context.Background())
	s.migration = m
	v, err := s.Status(context.Background())
	if err != nil || len(v.Notices) != 1 || !strings.Contains(v.Notices[0], "/old") || v.NoticeClose != "Fermer" {
		t.Fatalf("notices = %+v %q %v", v.Notices, v.NoticeClose, err)
	}
}
