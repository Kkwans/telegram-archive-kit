package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	takapp "telegramarchivekit/internal/app"
)

func TestNamespaceCacheIsolation(t *testing.T) {
	if profileKey("default") != "default" || profileKey("work-1") != "work-1" {
		t.Fatal("existing plain account keys changed")
	}
	if profileKey("资料") == profileKey("default") || profileKey("a.b") == profileKey("ab") {
		t.Fatal("different namespaces share a cache")
	}
	for _, ns := range []string{".", "..", "../demo", "a:b", "name."} {
		if tdlSessionPath(ns) != "" {
			t.Fatalf("invalid session path accepted: %q", ns)
		}
	}
}

func TestLiveDialogsStayInTheirSession(t *testing.T) {
	s := NewOnlineService(t.TempDir())
	s.refsNS = "first"
	chat := OnlineChat{ID: 7, Peer: "user:7", Name: "sample"}
	s.chats[chat.Peer] = chat
	if _, ok := s.Chat("second", chat.Peer); ok {
		t.Fatal("peer resolved in another session")
	}
	if _, ok := s.ChatByID("second", chat.ID); ok || len(s.Chats("second")) != 0 {
		t.Fatal("old session leaked into download or name matching")
	}
	if got, ok := s.Chat("first", chat.Peer); !ok || got != chat {
		t.Fatal("original session lost its dialog")
	}
}

func TestMatchOnlineChatByName(t *testing.T) {
	chats := []OnlineChat{
		{ID: 1, Name: "小反差"},
		{ID: 2, Name: "X wans"},
		{ID: 3, Name: "X.Wans (fan)"},
	}
	if chat, n := matchOnlineChatByName(chats, "小反差"); n != 1 || chat.ID != 1 {
		t.Fatalf("exact match = %+v, %d", chat, n)
	}
	if chat, n := matchOnlineChatByName(chats, "x wans"); n != 1 || chat.ID != 2 {
		t.Fatalf("case-insensitive match = %+v, %d", chat, n)
	}
	if _, n := matchOnlineChatByName(chats, "X Wans (fan)"); n != 1 {
		t.Fatalf("normalized match count = %d", n)
	}
	if _, n := matchOnlineChatByName(chats, "missing"); n != 0 {
		t.Fatalf("missing count = %d", n)
	}
	dupes := []OnlineChat{{ID: 4, Name: "同名"}, {ID: 5, Name: "同名"}}
	if _, n := matchOnlineChatByName(dupes, "同名"); n != 2 {
		t.Fatalf("duplicate count = %d", n)
	}
}

func TestAnnotateOnlineLocalClearsPreviousLibrary(t *testing.T) {
	t.Setenv("TAK_CONFIG_DIR", t.TempDir())
	t.Setenv("TAK_LIBRARY_ROOT", t.TempDir())
	facade, err := takapp.OpenFacade()
	if err != nil {
		t.Fatal(err)
	}
	dto := OnlineChatsDTO{Chats: []OnlineChat{{
		ID: 10, Archived: true, ArchivedLocally: true, LocalSlug: "previous",
		LocalMessages: 10, LocalMedia: 2, LocalUpdatedAt: "2026-01-01",
	}}}
	NewBridge(facade).annotateOnlineLocal(&dto)
	if got := dto.Chats[0]; got != (OnlineChat{ID: 10, Archived: true}) {
		t.Fatalf("unexpected chat after checking an empty library: %+v", got)
	}
}

func TestOnlineChatsCachedKeepsSnapshotWithoutLibraryScan(t *testing.T) {
	t.Setenv("TAK_CONFIG_DIR", t.TempDir())
	t.Setenv("TAK_LIBRARY_ROOT", t.TempDir())
	facade, err := takapp.OpenFacade()
	if err != nil {
		t.Fatal(err)
	}
	defer facade.Shutdown()
	bridge := NewBridge(facade)
	bridge.online.saveCache(facade.TdlNamespace(), OnlineChatsDTO{
		Chats: []OnlineChat{{
			ID: 10, Name: "cached", ArchivedLocally: true, LocalSlug: "saved",
		}},
		FetchedAt: 1,
	})
	cached := bridge.OnlineChatsCached()
	if cached == nil || len(cached.Chats) != 1 {
		t.Fatalf("cached snapshot = %+v", cached)
	}
	if got := cached.Chats[0]; !got.ArchivedLocally || got.LocalSlug != "saved" {
		t.Fatalf("cached local flags were changed by a library scan: %+v", got)
	}
	if cached.AccountKey == "" {
		t.Fatal("cached snapshot must identify its account")
	}
}

func TestSameNameDifferentIDOnlineChatsNeverCollide(t *testing.T) {
	t.Setenv("TAK_CONFIG_DIR", t.TempDir())
	libRoot := t.TempDir()
	t.Setenv("TAK_LIBRARY_ROOT", libRoot)

	// Import a local archive named "todo" with ID 111111.
	jsonPath := filepath.Join(t.TempDir(), "result.json")
	payload := `{"name":"todo","type":"private_supergroup","id":111111,"messages":[{"id":1,"type":"message","date":"2026-01-01T00:00:00","from":"u","text":"hi"}]}`
	if err := os.WriteFile(jsonPath, []byte(payload), 0644); err != nil {
		t.Fatal(err)
	}
	facade, err := takapp.OpenFacade()
	if err != nil {
		t.Fatal(err)
	}
	defer facade.Shutdown()
	if _, err := facade.ImportJSONFiles([]string{jsonPath}); err != nil {
		t.Fatal(err)
	}

	bridge := NewBridge(facade)

	// 1) localOnlineArchive must match ID 111111, and MUST NOT match same-name ID 2463959656.
	if got := bridge.localOnlineArchive(OnlineChat{ID: 111111, Name: "todo"}); !got.existed {
		t.Fatalf("expected ID 111111 to match local archive, got %+v", got)
	}
	if got := bridge.localOnlineArchive(OnlineChat{ID: 2463959656, Name: "todo"}); got.existed {
		t.Fatalf("same-name chat with different ID must NOT match existing archive: %+v", got)
	}

	// 2) annotateOnlineLocal must mark only ID 111111 as archived, leaving ID 2463959656 unarchived.
	dto := OnlineChatsDTO{
		Chats: []OnlineChat{
			{ID: 2463959656, Peer: "channel:2463959656", Name: "todo"},
			{ID: 111111, Peer: "channel:111111", Name: "todo"},
		},
	}
	bridge.annotateOnlineLocal(&dto)
	if dto.Chats[0].ArchivedLocally || dto.Chats[0].LocalSlug != "" {
		t.Fatalf("unarchived same-name chat was falsely linked: %+v", dto.Chats[0])
	}
	if !dto.Chats[1].ArchivedLocally || dto.Chats[1].LocalSlug == "" {
		t.Fatalf("archived chat was not linked by ID: %+v", dto.Chats[1])
	}

	// 3) Importing the second "todo" (ID 2463959656) creates a separate second workspace.
	jsonPath2 := filepath.Join(t.TempDir(), "result2.json")
	payload2 := `{"name":"todo","type":"private_supergroup","id":2463959656,"messages":[{"id":1,"type":"message","date":"2026-02-01T00:00:00","from":"u","text":"second"}]}`
	if err := os.WriteFile(jsonPath2, []byte(payload2), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := facade.ImportJSONFiles([]string{jsonPath2}); err != nil {
		t.Fatal(err)
	}
	if got := len(facade.ListChats()); got != 2 {
		t.Fatalf("expected 2 distinct local archives for same-name different-ID groups, got %d", got)
	}

	// A backfill preview must return the exact workspace selected by ID. The
	// frontend needs that identity after it falls back from online export.
	slugs := make(map[string]bool)
	for _, id := range []int64{111111, 2463959656} {
		local := bridge.localOnlineArchive(OnlineChat{ID: id, Name: "todo"})
		if !local.existed || local.slug == "" || slugs[local.slug] {
			t.Fatalf("chat %d resolved to an invalid or duplicate workspace: %+v", id, local)
		}
		slugs[local.slug] = true
		backfill, err := facade.PreviewBackfill(local.slug)
		if err != nil {
			t.Fatal(err)
		}
		preview := newOnlineExportPreview("peer", "todo", local, backfill)
		encoded, err := json.Marshal(preview)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			LocalSlug string `json:"localSlug"`
		}
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.LocalSlug != local.slug {
			t.Fatalf("chat %d preview workspace = %q, want %q", id, decoded.LocalSlug, local.slug)
		}
	}
}
