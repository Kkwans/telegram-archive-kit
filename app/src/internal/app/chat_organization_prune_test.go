package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPruneOrganizationSnapshotsKeepsNewestValid(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 25; i++ {
		name := fmt.Sprintf("snapshot-%020d-deadbeef.json", i)
		body := `{"version":1,"groups":[],"chats":{}}`
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	pruneOrganizationSnapshots(dir, 20)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 20 {
		t.Fatalf("expected 20 snapshots kept, got %d", len(entries))
	}
	oldest := entries[0].Name()
	wantOldest := fmt.Sprintf("snapshot-%020d-deadbeef.json", 6)
	if oldest != wantOldest {
		t.Fatalf("oldest kept = %s, want %s", oldest, wantOldest)
	}
}

func TestPlaybackCacheDirRespectsConfigOverride(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("TAK_CONFIG_DIR", cfg)
	got := playbackCacheDir(cfg)
	want := filepath.Join(cfg, "playback-cache")
	if got != want {
		t.Fatalf("playbackCacheDir = %q, want %q", got, want)
	}
}
