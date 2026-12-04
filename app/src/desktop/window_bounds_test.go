package main

import (
	"testing"
)

func TestWindowBoundsRoundTripAndClamp(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns updated default (+5% width = 1350x840).
	def := loadWindowBounds(dir)
	if def.Width != defaultWindowWidth || def.Height != defaultWindowHeight || def.Maximized {
		t.Fatalf("unexpected default bounds: %+v", def)
	}

	// Custom user-resized dimensions persist cleanly.
	want := windowBounds{Width: 1520, Height: 910, Maximized: false}
	if err := saveWindowBounds(dir, want); err != nil {
		t.Fatal(err)
	}
	got := loadWindowBounds(dir)
	if got != want {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
	}

	// Undersized or corrupted values clamp safely back to default.
	if err := saveWindowBounds(dir, windowBounds{Width: 400, Height: 300, Maximized: true}); err != nil {
		t.Fatal(err)
	}
	clamped := loadWindowBounds(dir)
	if clamped.Width != defaultWindowWidth || clamped.Height != defaultWindowHeight || !clamped.Maximized {
		t.Fatalf("expected clamped default size with preserved maximized flag, got %+v", clamped)
	}
}
