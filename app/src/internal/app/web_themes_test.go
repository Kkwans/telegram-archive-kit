package app

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	static "telegramarchivekit/assets"
)

func TestSyncLibraryUIAssetsPreservesLibrary(t *testing.T) {
	root := t.TempDir()
	a := &App{Settings: Settings{LibraryRoot: root}}
	untouched := []string{"library-data.js", "chats/sample/media/archive.jpg"}
	for _, path := range append(untouched, "reader.html") {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("existing"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := a.syncLibraryUIAssets(); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{
		"index.html", "reader.html", "gallery.html", "assets/themes.js", "assets/theme-icons.js",
		"assets/reader.css", "assets/reader.js", "assets/reader-chat.css", "assets/reader-chat.js",
		"assets/gallery.css", "assets/gallery.js",
		"assets/media-source.js", "assets/media-favorites.js", "assets/reader-flow.js", "assets/cinema.css", "assets/cinema.js",
		"assets/media-light.js", "assets/media-light.css", "assets/reader-calendar.js",
	} {
		want, err := fs.ReadFile(static.UI, "ui/"+filepath.Base(path))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(root, path)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("incorrect UI resource %s, read error %v", path, err)
		}
	}
	for _, path := range untouched {
		if got, err := os.ReadFile(filepath.Join(root, path)); err != nil || string(got) != "existing" {
			t.Errorf("unexpected library change at %s", path)
		}
	}
}

func TestReaderCoverSelectsLatestUsablePreview(t *testing.T) {
	arc := &Archive{}
	for _, step := range []struct {
		media Media
		want  string
	}{
		{Media{Kind: "image", Path: "media/large.jpg", Size: (2 << 20) + 1}, "null"},
		{Media{Kind: "video", Path: "media/test.mp4"}, "null"},
		{Media{Kind: "image", Path: "media/small.jpg", Size: 2 << 20}, `"media/small.jpg"`},
		{Media{Kind: "image", Thumb: "thumbs/missing.jpg"}, `"media/small.jpg"`},
		{Media{Kind: "video", Path: "media/clip.mp4", Thumb: "thumbs/a&b.jpg"}, `"thumbs/a\u0026b.jpg"`},
		{Media{Kind: "file", Path: "files/notes.txt", Thumb: "thumbs/report.jpg"}, `"thumbs/a\u0026b.jpg"`},
	} {
		arc.Messages = append(arc.Messages, Message{Media: []Media{step.media}})
		got, err := ReaderCoverScript(arc)
		if err != nil || string(got) != "window.__TAK_READER_COVER__ = "+step.want+";\n" {
			t.Fatalf("unexpected cover script %s, error %v", got, err)
		}
	}
}
