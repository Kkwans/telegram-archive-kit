package main

import (
	"testing"

	takapp "telegramarchivekit/internal/app"
)

func isolationBridge(t *testing.T) *Bridge {
	t.Helper()
	t.Setenv("TAK_CONFIG_DIR", t.TempDir())
	t.Setenv("TAK_LIBRARY_ROOT", t.TempDir())
	facade, err := takapp.OpenFacade()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(facade.ReleaseLibraryLock)
	return NewBridge(facade)
}

func TestCachedDialogsAfterLibrarySwitch(t *testing.T) {
	b := isolationBridge(t)
	ns := b.facade.TdlNamespace()
	b.online.saveCache(ns, OnlineChatsDTO{Chats: []OnlineChat{{ID: 11, Peer: "user:11", Type: "private", Name: "x", ArchivedLocally: true, LocalSlug: "previous", LocalMedia: 12}}})
	if err := b.facade.SwitchLibrary(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dto := b.OnlineChatsCached()
	if dto == nil || len(dto.Chats) != 1 {
		t.Fatal("the account snapshot should remain available")
	}
	if c := dto.Chats[0]; c.ArchivedLocally || c.LocalSlug != "" || c.LocalMedia != 0 {
		t.Error("previous library's local flags survived a switch")
	}
}

func TestAccountChangeDropsPreparedExportsAndStaleResponses(t *testing.T) {
	b := isolationBridge(t)
	ns := "default"
	old := OnlineChatsDTO{Chats: []OnlineChat{{ID: 1, Peer: "user:1", Name: "old"}}}
	b.online.saveCache(ns, old)
	b.online.saveCache("other", old)
	b.online.refsNS = ns
	b.online.chats["user:1"] = old.Chats[0]
	token := b.online.Prepare(ns, "user:1", old.Chats[0], nil, 0)
	other := b.online.Prepare("other", "user:1", old.Chats[0], nil, 0)
	b.clearSessionCaches(ns)
	b.online.saveCache(ns, old)
	if b.profile.acceptProfile(ns, "", AccountProfile{UserID: 1}, 0) || b.profile.Cached(ns) != nil {
		t.Fatal("a previous profile was restored")
	}
	if b.online.Cached(ns) != nil || len(b.online.Chats(ns)) != 0 {
		t.Fatal("old account snapshot was restored")
	}
	if _, ok := b.online.TakePrepared(ns, "user:1", token); ok {
		t.Fatal("old export still accessible")
	}
	if _, ok := b.online.TakePrepared("other", "user:1", other); !ok || b.online.Cached("other") == nil {
		t.Fatal("another namespace was cleared")
	}
	old.sessionRevision = b.online.revision(ns)
	b.online.saveCache(ns, old)
	if b.online.Cached(ns) == nil {
		t.Fatal("new login cannot update the snapshot")
	}
}
