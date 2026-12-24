package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenancePathsIncludesLegacyAndLocalCaches(t *testing.T) {
	var b Bridge
	_, _, _, tempDirs, _ := b.maintenancePaths()
	if len(tempDirs) == 0 {
		t.Fatal("expected at least one temp cache dir")
	}
	var hasRemote, hasPlayback bool
	for _, d := range tempDirs {
		base := strings.ToLower(filepath.Base(d))
		if base == "remote-cache" {
			hasRemote = true
		}
		if base == "playback-cache" {
			hasPlayback = true
		}
	}
	if !hasRemote || !hasPlayback {
		t.Fatalf("expected both remote-cache and playback-cache in %v", tempDirs)
	}
}
