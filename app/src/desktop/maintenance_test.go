package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanFilesInDirRespectsCutoffAndPrunesEmptySubdirs(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "old-sub")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(sub, "old.log")
	newFile := filepath.Join(dir, "fresh.log")
	if err := os.WriteFile(oldFile, []byte("old-data-12345"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte("fresh-data"), 0644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-96 * time.Hour)
	if err := os.Chtimes(oldFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	removed, freed := cleanFilesInDir(dir, time.Now().Add(-72*time.Hour), 0, nil)
	if removed != 1 || freed != int64(len("old-data-12345")) {
		t.Fatalf("unexpected clean result: removed=%d freed=%d", removed, freed)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("expected old file to be removed")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected fresh file to remain: %v", err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Fatal("expected empty subdir to be pruned")
	}
}

func TestTruncateDesktopLogKeepsTailSafely(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.log")
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte('a' + (i % 26))
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	freed := truncateDesktopLog(path, 512)
	if freed != 4096-512 {
		t.Fatalf("expected freed=%d, got %d", 4096-512, freed)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 512 || string(got) != string(data[len(data)-512:]) {
		t.Fatalf("tail mismatch: len=%d", len(got))
	}
}
