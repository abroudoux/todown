//go:build !darwin && !linux && !windows

package core

func osInhibitSleep() (func(), error) { return nil, nil }

func osNotify(title, msg string) {}
