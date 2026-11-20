package core

import "testing"

func TestKeepAwakeInhibitsOnceAndReleases(t *testing.T) {
	starts, stops := 0, 0
	old := inhibitSleep
	t.Cleanup(func() { inhibitSleep = old })
	inhibitSleep = func() (func(), error) {
		starts++
		return func() { stops++ }, nil
	}
	k := &keepAwake{logf: func(string, ...any) {}}
	k.set(true)
	k.set(true)
	if starts != 1 || stops != 0 {
		t.Fatalf("starts=%d stops=%d", starts, stops)
	}
	k.set(false)
	k.set(false)
	if stops != 1 {
		t.Fatalf("stops=%d", stops)
	}
	k.set(true)
	if starts != 2 {
		t.Fatalf("starts=%d", starts)
	}
}

func TestKeepAwakeUnsupportedIsQuiet(t *testing.T) {
	old := inhibitSleep
	t.Cleanup(func() { inhibitSleep = old })
	inhibitSleep = func() (func(), error) { return nil, nil }
	logged := 0
	k := &keepAwake{logf: func(string, ...any) { logged++ }}
	k.set(true)
	k.set(false)
	if logged != 0 || k.stop != nil {
		t.Fatalf("logged=%d", logged)
	}
}
