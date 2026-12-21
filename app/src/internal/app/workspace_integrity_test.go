package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"telegramarchivekit/internal/archive"
)

func integrityApp(t *testing.T) *App {
	t.Helper()
	cfg := t.TempDir()
	return &App{Settings: Settings{LibraryRoot: t.TempDir()}, ConfigDir: cfg, ConfigPath: filepath.Join(cfg, "config.json")}
}

func integrityFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceDocumentCollisionsPreserveAllCopies(t *testing.T) {
	a := integrityApp(t)
	slug := "chat_docs"
	src := filepath.Join(a.mediaDir(slug), "42_1_doc.zip")
	for _, body := range []string{"a", "bb", "ccc"} {
		integrityFile(t, src, body)
		if _, err := a.organizeDocumentFiles(slug); err != nil {
			t.Fatal(err)
		}
	}
	files, _, err := archive.ScanMedia(a.filesDir(slug))
	if err != nil {
		t.Fatal(err)
	}
	if len(files["1"]) != 3 {
		t.Fatalf("overwrote a previous document: %+v", files["1"])
	}
}

func TestWorkspaceInterruptedFilesNeverSatisfyBackfill(t *testing.T) {
	a := integrityApp(t)
	slug := "chat_partial"
	integrityFile(t, a.workspaceMetaPath(slug), "{}")
	integrityFile(t, a.sourcePath(slug), `{"id":42,"messages":[{"id":1,"file":"doc.zip"},{"id":2,"file":"movie.mp4"}]}`)
	names := []string{"42_1_doc.zip.tak-part", "42_1_doc.zip.partial", "msg_1__doc.zip.tmp", "42_2_movie.mp4.download", "42_2_movie.mp4_thumb.jpg"}
	for _, name := range names {
		integrityFile(t, filepath.Join(a.mediaDir(slug), name), "unfinished")
	}
	count, _, err := a.generateMissingJSON(slug)
	if err != nil || count != 2 {
		t.Errorf("missing count = %d, err = %v", count, err)
	}
	done, _ := a.downloadExistingSnapshot(slug, downloadPlan{IDs: map[string]int64{"1": 0, "2": 0}})
	if len(done) != 0 {
		t.Errorf("unfinished files reported complete: %v", done)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(a.mediaDir(slug), name)); err != nil {
			t.Errorf("moved a download in progress: %v", err)
		}
	}
	integrityFile(t, filepath.Join(a.mediaDir(slug), "42_1_doc.zip"), "")
	_, summary, err := scanWorkspaceCatalog(context.Background(), a.Settings.LibraryRoot, slug)
	if err != nil || summary.Total != 0 {
		t.Errorf("catalog included incomplete media: %+v, %v", summary, err)
	}
}

func TestWorkspaceImportSeparatesPeerFamilies(t *testing.T) {
	a := integrityApp(t)
	src := filepath.Join(t.TempDir(), "result.json")
	ingest := func(kind string, id int) WorkspaceMeta {
		t.Helper()
		if err := writeJSON(src, map[string]any{"name": "same", "id": 42, "type": kind, "messages": []map[string]int{{"id": id}}}); err != nil {
			t.Fatal(err)
		}
		m, _, err := a.importResultJSONMode(src, false)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	group := ingest("private_supergroup", 1)
	user := ingest("personal_chat", 1)
	again := ingest("public_group", 2)
	if group.Slug == user.Slug || again.Slug != group.Slug || again.MessageCount != 2 {
		t.Fatalf("same-number identities: group=%s user=%s updated=%s (%d messages)", group.Slug, user.Slug, again.Slug, again.MessageCount)
	}
	f := &Facade{a: a}
	if err := f.BindChatIdentity(group.Slug, "42", "same", "bot"); err == nil {
		t.Fatal("rebound a group workspace to a bot with the same numeric ID")
	}
	for _, pair := range [][2]string{{"group", "private_supergroup"}, {"channel", "public_channel"}, {"private", "personal_chat"}, {"bot", "personal_chat"}, {"official", "private_group"}, {"", "user"}} {
		if !CompatibleChatTypes(pair[0], pair[1]) {
			t.Errorf("unexpected type conflict: %v", pair)
		}
	}
}

func TestWorkspaceOfficialMovePreflightsDestination(t *testing.T) {
	a := integrityApp(t)
	f := &Facade{a: a}
	slug := "chat_test"
	integrityFile(t, a.workspaceMetaPath(slug), `{"slug":"chat_test"}`)
	integrityFile(t, a.officialIndexPath(slug), "{broken")
	for _, target := range []string{"..", "missing", slug} {
		folder := t.TempDir()
		source := filepath.Join(folder, "messages.html")
		integrityFile(t, source, `<div id="message1">abc</div>`)
		if _, err := f.ImportOfficial(folder, target, "move"); err == nil {
			t.Errorf("accepted invalid target %q", target)
		}
		if _, err := os.Stat(source); err != nil {
			t.Errorf("source moved despite invalid target %q: %v", target, err)
		}
	}
}

func TestWorkspaceOfficialTitleMustBeUnique(t *testing.T) {
	list := []WorkspaceMeta{
		{Slug: "a", Chat: Chat{ID: "11", Name: "Shared"}},
		{Slug: "b", Chat: Chat{ID: "22", Name: "shared"}},
	}
	if got := uniqueOfficialWorkspace(list[:1], " shared "); got != "a" {
		t.Fatalf("unique match = %q", got)
	}
	if got := uniqueOfficialWorkspace(list, "shared"); got != "" {
		t.Fatalf("automatically matched ambiguous export to %q", got)
	}
}

func TestWorkspaceImportDoesNotFallBackAfterPeerConflict(t *testing.T) {
	a := integrityApp(t)
	target := Chat{ID: "42", Type: "personal_chat", Name: "shared"}
	save := func(slug string, chat Chat) {
		t.Helper()
		if err := a.writeWorkspaceMeta(slug, WorkspaceMeta{Slug: slug, Chat: chat}); err != nil {
			t.Fatal(err)
		}
	}
	save("legacy", Chat{Type: "private_group", Name: target.Name})
	if slug, found := a.findWorkspaceByChat(target); found {
		t.Fatalf("matched incompatible legacy workspace %s", slug)
	}
	save("legacy", Chat{Type: "official", Name: target.Name})
	save("group", Chat{ID: target.ID, Type: "private_group", Name: "other"})
	if slug, found := a.findWorkspaceByChat(target); found {
		t.Fatalf("title fallback after ID conflict matched %s", slug)
	}
}

func TestWorkspaceProjectionPreservedOnUnreadableMetadata(t *testing.T) {
	a := integrityApp(t)
	writeTestWorkspace(t, a.Settings.LibraryRoot, "chat_one", "One")
	writeTestWorkspace(t, a.Settings.LibraryRoot, "chat_two", "Two")
	if err := a.buildLibrary(); err != nil {
		t.Fatal(err)
	}
	saved := map[string]string{}
	for _, name := range []string{"library.json", "library-data.js"} {
		path := filepath.Join(a.Settings.LibraryRoot, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		saved[path] = string(data)
	}
	integrityFile(t, a.workspaceMetaPath("chat_two"), "{broken")
	if err := a.buildLibrary(); err == nil {
		t.Error("published incomplete workspace list")
	}
	for path, before := range saved {
		if got, err := os.ReadFile(path); err != nil || string(got) != before {
			t.Errorf("projection changed after metadata read failed: %s", path)
		}
	}
}

func TestWorkspaceOfficialIndexChecksActualFiles(t *testing.T) {
	for _, mode := range []string{"managed", "referenced"} {
		t.Run(mode, func(t *testing.T) {
			a := integrityApp(t)
			slug := "chat_official"
			integrityFile(t, a.sourcePath(slug), `{"id":42,"messages":[{"id":1,"file":"a.zip","file_size":3},{"id":2,"file":"b.zip","file_size":3}]}`)
			root := a.managedOfficialRoot(slug, "export")
			if mode == "referenced" {
				root = t.TempDir()
			}
			integrityFile(t, filepath.Join(root, "messages.html"), `<div id="message1"><a class="file" href="a.zip">A</a></div><div id="message2"><a class="file" href="b.zip">B</a></div>`)
			integrityFile(t, filepath.Join(root, "a.zip"), "aaa")
			integrityFile(t, filepath.Join(root, "b.zip"), "bbb")
			if err := writeJSON(a.workspaceMetaPath(slug), WorkspaceMeta{Slug: slug}); err != nil {
				t.Fatal(err)
			}
			if _, err := a.registerOfficialExport(slug, root, mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(root, "a.zip")); err != nil {
				t.Fatal(err)
			}
			integrityFile(t, filepath.Join(root, "b.zip"), "b")
			arc, err := a.verifyWorkspace(slug)
			if err != nil || len(arc.Missing) != 2 || arc.Stats.SizeMismatch != 1 {
				t.Fatalf("stale index masked missing files: %+v, %v", arc, err)
			}
		})
	}
}

func TestWorkspaceBuildRejectsInvalidSlugBeforeMovingFiles(t *testing.T) {
	a := integrityApp(t)
	path := filepath.Join(a.Settings.LibraryRoot, "media", "42_1_doc.zip")
	integrityFile(t, path, "doc")
	if _, err := a.buildWorkspaceWithCovers(context.Background(), "..", false, false, nil); err == nil {
		t.Fatal("accepted invalid workspace")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("moved files outside the requested workspace")
	}
}

func TestWorkspaceBuildRejectsConflictingSource(t *testing.T) {
	a := integrityApp(t)
	slug := "chat_mismatch"
	if err := a.writeWorkspaceMeta(slug, WorkspaceMeta{Slug: slug, Chat: Chat{ID: "42", Type: "personal_chat"}}); err != nil {
		t.Fatal(err)
	}
	integrityFile(t, a.sourcePath(slug), `{"id":42,"type":"private_channel","messages":[{"id":1,"file":"clip.mp4"}]}`)
	path := filepath.Join(a.dataDir(slug), "archive-data.js")
	integrityFile(t, path, "existing")
	if _, err := a.verifyWorkspace(slug); err == nil {
		t.Fatal("accepted foreign media for verification")
	}
	if _, err := a.buildWorkspaceWithCovers(context.Background(), slug, false, false, nil); err == nil {
		t.Fatal("accepted foreign source")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "existing" {
		t.Fatal("overwrote the existing viewer")
	}
}

func TestWorkspaceMetadataReportAndAggregatedError(t *testing.T) {
	a := integrityApp(t)
	writeTestWorkspace(t, a.Settings.LibraryRoot, "chat_ok", "OK")
	integrityFile(t, a.workspaceMetaPath("chat_zero"), "")
	integrityFile(t, a.workspaceMetaPath("chat_bad"), "{broken")

	report, err := a.CheckLibraryMetadata()
	if err != nil {
		t.Fatalf("CheckLibraryMetadata failed: %v", err)
	}
	if report.Total != 3 || report.Valid != 1 || len(report.Damaged) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := a.scanWorkspaces(true); err == nil {
		t.Fatal("expected scanWorkspaces(true) to fail when damaged files exist")
	} else if got := err.Error(); !containsAll(got, "2 个聊天", "chat_bad", "chat_zero") {
		t.Fatalf("expected aggregated metadata error, got %q", got)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
