package platform

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAtomicWriteFileCreateAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")

	first := []byte(`{"slug":"one","media_count":0}`)
	if err := AtomicWriteFile(path, first, 0644); err != nil {
		t.Fatalf("first write: %v", err)
	}
	second := []byte(`{"slug":"one","media_count":9}`)
	if err := AtomicWriteFile(path, second, 0644); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(got, second) {
		t.Fatalf("got %q, want %q", got, second)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tak-write-") {
			t.Fatalf("unexpected temp file left behind: %s", e.Name())
		}
	}
}

func TestVerifyWrittenFileDetectsCorruption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")
	want := []byte(`{"count":80}`)

	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := verifyWrittenFile(path, want); err == nil {
		t.Fatal("expected error for 0-byte file")
	}

	// Same length as want, stale content.
	stale := []byte(`{"count":00}`)
	if len(stale) != len(want) {
		t.Fatalf("test setup error: len mismatch %d vs %d", len(stale), len(want))
	}
	if err := os.WriteFile(path, stale, 0644); err != nil {
		t.Fatal(err)
	}
	if err := verifyWrittenFile(path, want); err == nil {
		t.Fatal("expected error for same-length stale content")
	}

	if err := writeFileDirectVerified(path, want, 0644); err != nil {
		t.Fatalf("writeFileDirectVerified: %v", err)
	}
	if err := verifyWrittenFile(path, want); err != nil {
		t.Fatalf("verifyWrittenFile after direct write: %v", err)
	}
}

func TestAtomicWriteFileManagedDriveWritesDirectly(t *testing.T) {
	dir := t.TempDir()
	if len(dir) < 2 || dir[1] != ':' {
		t.Skip("non-drive-letter temp path")
	}
	unmark := MarkManagedRemoteDrive(dir[:1])
	t.Cleanup(unmark)

	if !IsManagedRemoteDrive(dir) {
		t.Fatalf("expected IsManagedRemoteDrive(%q) = true", dir)
	}
	path := filepath.Join(dir, "workspace.json")
	payload := []byte(`{"slug":"chat_av","media_count":37}`)
	if err := AtomicWriteFile(path, payload, 0644); err != nil {
		t.Fatalf("AtomicWriteFile on managed drive: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %q, want %q", got, payload)
	}
}
