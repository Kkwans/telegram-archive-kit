package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultWindowWidth  = 1350
	defaultWindowHeight = 840
	minWindowWidth      = 1120
	minWindowHeight     = 700
	maxSavedWindowW     = 4096
	maxSavedWindowH     = 2560
)

type windowBounds struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized,omitempty"`
}

func defaultWindowBounds() windowBounds {
	return windowBounds{
		Width:  defaultWindowWidth,
		Height: defaultWindowHeight,
	}
}

func clampWindowBounds(b windowBounds) windowBounds {
	if b.Width < minWindowWidth || b.Width > maxSavedWindowW {
		b.Width = defaultWindowWidth
	}
	if b.Height < minWindowHeight || b.Height > maxSavedWindowH {
		b.Height = defaultWindowHeight
	}
	return b
}

func windowBoundsPath(configDir string) string {
	return filepath.Join(configDir, "window-state.json")
}

func loadWindowBounds(configDir string) windowBounds {
	if configDir == "" {
		return defaultWindowBounds()
	}
	raw, err := os.ReadFile(windowBoundsPath(configDir))
	if err != nil {
		return defaultWindowBounds()
	}
	var b windowBounds
	if json.Unmarshal(raw, &b) != nil {
		return defaultWindowBounds()
	}
	return clampWindowBounds(b)
}

func saveWindowBounds(configDir string, next windowBounds) error {
	if configDir == "" {
		return nil
	}
	next = clampWindowBounds(next)
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	path := windowBoundsPath(configDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var (
	windowBoundsMu    sync.Mutex
	windowBoundsTimer *time.Timer
	windowBoundsLast  windowBounds
)

func (b *Bridge) captureWindowBounds() {
	if b == nil || b.window == nil || b.facade == nil {
		return
	}
	if b.window.IsMinimised() || b.window.IsFullscreen() {
		return
	}
	configDir := b.facade.ConfigDir()
	w, h := b.window.Size()
	maximized := b.window.IsMaximised()

	windowBoundsMu.Lock()
	if windowBoundsLast.Width == 0 {
		windowBoundsLast = loadWindowBounds(configDir)
	}
	next := windowBoundsLast
	next.Maximized = maximized
	if !maximized && w >= minWindowWidth && h >= minWindowHeight && w <= maxSavedWindowW && h <= maxSavedWindowH {
		next.Width = w
		next.Height = h
	}
	windowBoundsLast = next
	windowBoundsMu.Unlock()

	_ = saveWindowBounds(configDir, next)
}

func (b *Bridge) scheduleSaveWindowBounds() {
	windowBoundsMu.Lock()
	if windowBoundsTimer != nil {
		windowBoundsTimer.Stop()
	}
	windowBoundsTimer = time.AfterFunc(320*time.Millisecond, func() {
		b.captureWindowBounds()
	})
	windowBoundsMu.Unlock()
}
