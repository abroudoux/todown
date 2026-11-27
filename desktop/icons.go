package main

import _ "embed"

// The icons drawn by build/make-icon.swift (wails3 task icons), committed.

// appIcon is the app icon (About box, window icon on Linux).
//
//go:embed build/appicon.png
var appIcon []byte

// trayIcon is the tray icon on Windows and Linux: the orange elephant.
//
//go:embed build/tray.png
var trayIcon []byte

// trayTemplateIcon is the macOS menu bar icon: a black template, tinted by
// the system for light and dark menu bars.
//
//go:embed build/tray-template.png
var trayTemplateIcon []byte
