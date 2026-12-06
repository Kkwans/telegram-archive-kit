package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"telegramarchivekit/internal/model"
)

func writeTestWorkspace(t *testing.T, root, slug, name string) {
	t.Helper()
	dir := filepath.Join(root, "chats", slug)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	meta := model.WorkspaceMeta{
		Slug: slug,
		Chat: model.Chat{Name: name, Type: "private_channel", ID: "1001"},
	}
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workspace.json"), data, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestEditChatOrganizationReorderGroupsAndChats(t *testing.T) {
	root := t.TempDir()
	writeTestWorkspace(t, root, "alpha", "Alpha")
	writeTestWorkspace(t, root, "beta", "Beta")
	writeTestWorkspace(t, root, "gamma", "Gamma")

	f := &Facade{a: &App{Settings: Settings{LibraryRoot: root}}}
	key := libraryFingerprint(root)

	if _, err := f.EditChatOrganization(ChatOrganizationEdit{LibraryKey: key, Action: "create", Name: "G1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.EditChatOrganization(ChatOrganizationEdit{LibraryKey: key, Action: "create", Name: "G2"}); err != nil {
		t.Fatal(err)
	}
	list, err := f.LibraryChats()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(list.Groups))
	}
	g1, g2 := list.Groups[0].ID, list.Groups[1].ID

	// Reorder groups: G2 before G1.
	if _, err := f.EditChatOrganization(ChatOrganizationEdit{
		LibraryKey: key,
		Action:     "reorder-groups",
		Slugs:      []string{g2, g1},
	}); err != nil {
		t.Fatal(err)
	}
	list, err = f.LibraryChats()
	if err != nil {
		t.Fatal(err)
	}
	if list.Groups[0].ID != g2 || list.Groups[1].ID != g1 {
		t.Fatalf("expected group order [%s, %s], got [%s, %s]", g2, g1, list.Groups[0].ID, list.Groups[1].ID)
	}

	// Reorder chats + atomically move gamma into g2.
	if _, err := f.EditChatOrganization(ChatOrganizationEdit{
		LibraryKey: key,
		Action:     "reorder-chats",
		Slug:       "gamma",
		GroupID:    g2,
		Slugs:      []string{"gamma", "beta", "alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	list, err = f.LibraryChats()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Chats) != 3 {
		t.Fatalf("expected 3 chats, got %d", len(list.Chats))
	}
	if list.Chats[0].Slug != "gamma" || list.Chats[1].Slug != "beta" || list.Chats[2].Slug != "alpha" {
		t.Fatalf("expected chat order [gamma, beta, alpha], got [%s, %s, %s]",
			list.Chats[0].Slug, list.Chats[1].Slug, list.Chats[2].Slug)
	}
	if list.Chats[0].GroupID != g2 {
		t.Fatalf("expected gamma to be moved into %s, got %q", g2, list.Chats[0].GroupID)
	}
}
