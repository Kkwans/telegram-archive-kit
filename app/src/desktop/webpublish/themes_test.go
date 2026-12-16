package webpublish

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"telegramarchivekit/assets"
	"telegramarchivekit/internal/model"
)

func TestThemeMigrationPreservesRestrictedScope(t *testing.T) {
	file := filepath.Join(t.TempDir(), "web-publication.json")
	if defaults := readConfig(file); !slices.Equal(defaults.Themes, []string{"classic"}) {
		t.Fatalf("unexpected default themes: %v", defaults.Themes)
	}
	for _, tc := range []struct {
		field  string
		resume bool
		themes string
	}{
		{"", true, "classic"},
		{`,"themes":["gallery","reader","gallery"]`, true, "gallery,reader"},
		{`,"themes":[]`, false, "classic"},
		{`,"themes":null`, false, "classic"},
		{`,"themes":["reader","unknown"]`, false, "classic"},
		{`,"themes":"reader"`, false, "classic"},
	} {
		fixtureFile(t, file, []byte(`{"port":8780,"resume":true,"tailscale":true,"scope":{"chats":[{"slug":"one","id":"42"}]}`+tc.field+`}`))
		cfg := readConfig(file)
		if cfg.Resume != tc.resume || strings.Join(cfg.Themes, ",") != tc.themes ||
			cfg.Adapter != "" || !cfg.Tailscale || cfg.Scope.All || !slices.Equal(cfg.Scope.Chats, []Selection{{"one", "42"}}) {
			t.Errorf("migration of %q changed saved access settings: %+v", tc.field, cfg)
		}
	}
}

func TestPublishedThemeRoutes(t *testing.T) {
	site := NewSite(t.TempDir())
	defer site.Close()
	all := map[string][]string{
		"classic": {"/index.html"},
		"reader":  {"/reader.html", "/assets/reader.css", "/assets/reader.js", "/assets/reader-chat.css", "/assets/reader-chat.js", "/assets/reader-flow.js", "/assets/reader-calendar.js"},
		"gallery": {"/gallery.html", "/assets/gallery.css", "/assets/gallery.js"},
	}
	for _, themes := range [][]string{{"classic"}, {"gallery", "classic", "reader"}, {"reader", "gallery"}, {"reader"}, {"gallery"}} {
		site.Publish(Catalog{}, Scope{All: true}, themes...)
		root := get(t, site, "/", 200, "")
		want, err := assets.UI.ReadFile("ui" + all[themes[0]][0])
		if err != nil || !bytes.Equal(root.Body.Bytes(), want) || !strings.Contains(root.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("root for %v does not serve the first selected page: %v", themes, err)
		}
		script := get(t, site, "/assets/themes.js", 200, "")
		if !strings.Contains(script.Header().Get("Cache-Control"), "no-store") ||
			!strings.HasPrefix(script.Header().Get("Content-Type"), "text/javascript") ||
			script.Body.String() != `window.__TAK_THEMES__ = ["`+strings.Join(themes, `","`)+`"];`+"\n" {
			t.Fatalf("incorrect theme script for %v: %s", themes, script.Body.String())
		}
		for name, paths := range all {
			code := http.StatusNotFound
			if slices.Contains(themes, name) {
				code = http.StatusOK
			}
			for _, path := range paths {
				get(t, site, path, code, "")
			}
		}
		modern := http.StatusNotFound
		if slices.Contains(themes, "reader") || slices.Contains(themes, "gallery") {
			modern = http.StatusOK
		}
		for _, path := range []string{"/assets/cinema.js", "/assets/cinema.css", "/assets/media-source.js", "/assets/media-favorites.js"} {
			get(t, site, path, modern, "")
		}
		for _, path := range []string{"/assets/app.js", "/assets/app.css", "/assets/theme-icons.js", "/assets/tak-bridge.js", "/assets/media-light.js", "/assets/media-light.css"} {
			get(t, site, path, 200, "")
		}
	}
	for _, path := range []string{"/assets/gallery.html", "/gallery.js", "/assets/../reader.html", "/unknown.html", "/assets/icon-new.png"} {
		get(t, site, path, 404, "")
	}
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/assets/themes.js", nil))
	if w.Code != http.StatusOK || w.Body.Len() > 0 {
		t.Fatalf("unexpected HEAD response: %d, %d bytes", w.Code, w.Body.Len())
	}
}

func TestReaderCoverOnlyUsesPublishedMedia(t *testing.T) {
	library := t.TempDir()
	workspace := filepath.Join(library, "chats", "one")
	writeArchive(t, workspace, "公开", "公开正文", []model.Media{
		{Kind: "image", Name: "私有.jpg", Path: "source/私有.jpg"},
		{Kind: "image", Name: "图片.jpg", Path: "media/public.jpg", Thumb: "thumbs/public.jpg"},
	})
	fixtureFile(t, filepath.Join(workspace, "media", "public.jpg"), []byte("image"))
	fixtureFile(t, filepath.Join(workspace, "thumbs", "public.jpg"), []byte("preview"))
	writeArchive(t, filepath.Join(library, "chats", "hidden"), "隐藏", "未发布", nil)
	fixtureJSON(t, filepath.Join(library, "library.json"), model.LibraryManifest{Chats: []model.LibraryChat{
		{Slug: "one", ID: "1", Name: "公开", DataScript: "chats/one/data/archive-data.js"},
		{Slug: "hidden", ID: "2", Name: "隐藏", DataScript: "chats/hidden/data/archive-data.js"},
	}})
	catalog, err := ReadCatalog(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	site := NewSite(library)
	defer site.Close()
	scope := Scope{Chats: []Selection{{"one", "1"}}}
	const cover = "/chats/one/data/reader-cover.js"
	site.Publish(catalog, scope)
	get(t, site, cover, 404, "")
	site.Publish(catalog, scope, "reader")
	get(t, site, "/chats/one/messages.html", 200, "")
	get(t, site, "/chats/hidden/messages.html?reader=1", 404, "")
	get(t, site, "/chats/hidden/data/reader-cover.js", 404, "")
	if strings.Contains(get(t, site, "/library-data.js", 200, "").Body.String(), "隐藏") {
		t.Fatal("reader exposed an unselected chat")
	}
	body := get(t, site, cover, 200, "").Body.String()
	ref := regexp.MustCompile(`_media/[0-9a-f]{32}`).FindString(body)
	if ref == "" || !strings.Contains(body, "window.__TAK_READER_COVER__") || strings.Contains(body, "私有") || strings.Contains(body, "public.jpg") {
		t.Fatalf("cover must use a scoped, rewritten media path: %s", body)
	}
	get(t, site, "/chats/one/"+ref, 200, "")
	site.Publish(catalog, scope, "gallery")
	get(t, site, cover, 404, "")
	get(t, site, "/chats/one/data/media-index.js", 200, "")
	site.Publish(catalog, Scope{Chats: []Selection{{"one", "wrong-id"}}}, "reader", "gallery")
	get(t, site, cover, 404, "")
	get(t, site, "/chats/one/"+ref, 404, "")
	if site.Publish(catalog, Scope{All: true}, "unknown") != 0 {
		t.Fatal("invalid themes must not leave a data-only deployment running")
	}
	get(t, site, "/chats/one/messages.html", 404, "")
}
