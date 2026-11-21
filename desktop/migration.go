package main

import (
	"context"
	"log"
	"sync"

	"github.com/abroudoux/todown/internal/migrate"
)

// migration takes over an older todown (internal/migrate) when the app
// starts, in the background: the host is reached only once it is over, and
// the window shows what it is doing and what it could not take over.
type migration struct {
	run  func(logf func(string, ...any), progress func(string)) (migrate.Result, error)
	done chan struct{}

	mu       sync.Mutex
	message  string
	warnings []string
	err      error
}

func newMigration(run func(logf func(string, ...any), progress func(string)) (migrate.Result, error)) *migration {
	return &migration{run: run, done: make(chan struct{})}
}

// start runs the migration once, in the background.
func (m *migration) start() {
	go func() {
		defer close(m.done)
		res, err := m.run(log.Printf, func(msg string) {
			m.mu.Lock()
			m.message = msg
			m.mu.Unlock()
		})
		if err != nil {
			log.Printf("migration: %v", err)
		}
		m.mu.Lock()
		m.message, m.warnings, m.err = "", res.Warnings, err
		m.mu.Unlock()
	}()
}

// wait blocks until the migration is over; its error stops the host from
// starting (it would create the new state folder).
func (m *migration) wait(ctx context.Context) error {
	if m == nil {
		return nil
	}
	select {
	case <-m.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return migrationError{m.err}
	}
	return nil
}

type migrationError struct{ err error }

func (e migrationError) Error() string {
	return "migration de l'ancienne installation : " + e.err.Error()
}
func (e migrationError) Unwrap() error { return e.err }

// MigrationView is what the window shows of the migration.
type MigrationView struct {
	Running  bool     `json:"running"`
	Message  string   `json:"message"`  // « Arrêt de l'ancien suivi de todown… » while waiting
	Warnings []string `json:"warnings"` // what was not taken over, and what to do
}

func (m *migration) view() MigrationView {
	if m == nil {
		return MigrationView{Warnings: []string{}}
	}
	running := true
	select {
	case <-m.done:
		running = false
	default:
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := MigrationView{Running: running, Message: m.message, Warnings: append([]string{}, m.warnings...)}
	if running && v.Message == "" {
		v.Message = "Reprise de l'ancienne installation de todown…"
	}
	return v
}
