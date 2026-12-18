package webpublish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"telegramarchivekit/internal/model"
)

func TestContentIdentityMatchesPublishedChat(t *testing.T) {
	root := t.TempDir()
	slug := "sample"
	fixtureJSON(t, filepath.Join(root, "library.json"), model.LibraryManifest{Chats: []model.LibraryChat{{ID: "100", Slug: slug, Type: "private_supergroup", Name: "same", DataScript: "chats/sample/data/archive-data.js", Pages: 1}}})
	index, err := ReadCatalog(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, kind string
		ok       bool
	}{{"200", "private_supergroup", false}, {"100", "personal_chat", false}, {"100", "private_supergroup", true}} {
		payload, _ := json.Marshal(model.Archive{Chat: model.Chat{ID: tc.id, Type: tc.kind, Name: "same"}, Messages: []model.Message{{ID: "1", Type: "message", Text: "sample-only"}}})
		fixtureFile(t, filepath.Join(root, "chats", slug, "data", "archive-data.js"), append(append([]byte("window.__TAK_CHAT_DATA__ = "), payload...), ';'))
		site := NewSite(root)
		site.Publish(index, Scope{Chats: []Selection{{Slug: slug, ID: "100"}}}, "classic", "reader", "gallery")
		for _, file := range []string{"messages.html", "data/timeline.js", "data/search-index.js"} {
			w := httptest.NewRecorder()
			site.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/chats/sample/"+file, nil))
			if (w.Code == 200) != tc.ok || strings.Contains(w.Body.String(), "sample-only") != tc.ok {
				t.Errorf("chat %s/%s route %s returned %d", tc.kind, tc.id, file, w.Code)
			}
		}
		site.Close()
	}
}

func TestWorkerPausesOnReusedLibraryRoot(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	marker := filepath.Join(root, ".runtime", "library-id")
	id := strings.Repeat("a", 32)
	fixtureFile(t, marker, []byte(id))
	fixtureJSON(t, filepath.Join(root, "library.json"), model.LibraryManifest{Chats: []model.LibraryChat{{ID: "100", Slug: "sample", Name: "one", DataScript: "chats/sample/data/archive-data.js", Pages: 1}}})
	current := func() string { return root }
	discover := func(context.Context) Network { return Network{} }
	m := NewManager(dir, current, discover, func(bool) error { return nil })
	if err := m.Save(Config{Port: 8780, Adapter: "fixture", Scope: Scope{All: true}}, true); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	waitStatus(t, m, func(s Status) bool { return s.Published == 1 })
	m.mu.Lock()
	site := m.site
	m.mu.Unlock()
	get(t, site, "/library-data.js", 200, "")
	fixtureFile(t, marker, []byte(strings.Repeat("b", 32)))
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest("GET", "/library-data.js", nil))
	if w.Code == 200 {
		t.Error("a reused path still returned the previous catalog")
	}
	m.Close()
	restored := NewManager(dir, current, discover, nil)
	defer restored.Close()
	restored.resume(false)
	waitStatus(t, restored, func(s Status) bool { return s.NetworkReady && (s.Published != 0 || s.ChatError != "") })
	if got := restored.Status(false); got.Published != 0 || got.ChatError == "" {
		t.Fatalf("worker resumed the wrong library: %d", got.Published)
	}
	fixtureFile(t, marker, []byte(id))
	restored.signal()
	waitStatus(t, restored, func(s Status) bool { return s.Published == 1 })
}
