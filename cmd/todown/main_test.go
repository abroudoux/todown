package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/migrate"
)

func TestReportMigrationShowsWarningsEvenWhenNothingMigrated(t *testing.T) {
	var b bytes.Buffer
	reportMigration(&b, migrate.Result{Warnings: []string{migrate.ConflictWarning("/old", "/new")}})
	out := b.String()
	if !strings.Contains(out, "Une ancienne installation de todown existe encore dans /old") || strings.Contains(out, "reprise\n") {
		t.Fatalf("sortie = %q", out)
	}
	b.Reset()
	reportMigration(&b, migrate.Result{})
	if b.Len() != 0 {
		t.Fatalf("rien attendu, got %q", b.String())
	}
}
