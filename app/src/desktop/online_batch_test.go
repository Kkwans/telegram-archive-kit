package main

import (
	"context"
	"errors"
	"testing"

	takapp "telegramarchivekit/internal/app"
)

func TestCancelResumedBatchPreservesCompletedRows(t *testing.T) {
	b := &Bridge{online: NewOnlineService(t.TempDir())}
	items := []onlineBatchRequestItem{{State: "done"}, {State: "paused"}, {}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stopped []int
	err := b.runOnlineUpdateBatch(ctx, items, func(i int, patch takapp.BatchItemUpdate) {
		if patch.State == "stopped" {
			stopped = append(stopped, i)
		}
	}, func(int, string) {}, nil, []int{1, 2, 0})
	if !errors.Is(err, context.Canceled) || len(stopped) != 2 || stopped[0] != 1 || stopped[1] != 2 {
		t.Fatalf("stopped rows = %v, want [1 2], err = %v", stopped, err)
	}
}

func TestMatchRetryChatUsesStoredOnlineName(t *testing.T) {
	item := takapp.TaskBatchItemDTO{Name: "闪现", OnlineName: "闪现", Slug: "chat_1"}
	chats := []OnlineChat{{Peer: "user:1", ID: 1, Name: "闪现"}}
	chat, ok := matchRetryChat(item, chats, nil)
	if !ok || chat.Peer != "user:1" {
		t.Fatalf("expected stored online name to match, got %+v ok=%v", chat, ok)
	}
}

func TestMatchRetryChatUsesLocalChatID(t *testing.T) {
	item := takapp.TaskBatchItemDTO{Name: "旧名称", Slug: "chat_1"}
	chats := []OnlineChat{{Peer: "channel:9", ID: 9, Name: "新名称"}}
	locals := []takapp.ChatDTO{{Slug: "chat_1", Name: "旧名称", ID: "9"}}
	chat, ok := matchRetryChat(item, chats, locals)
	if !ok || chat.Peer != "channel:9" {
		t.Fatalf("expected local id match, got %+v ok=%v", chat, ok)
	}
}

func TestMatchRetryChatDistinguishesPeerTypes(t *testing.T) {
	item := takapp.TaskBatchItemDTO{Slug: "chat_1"}
	chats := []OnlineChat{
		{Peer: "user:9", ID: 9, Type: "private"},
		{Peer: "channel:9", ID: 9, Type: "channel"},
	}
	locals := []takapp.ChatDTO{{Slug: "chat_1", ID: "9", Type: "private_channel"}}
	if got, ok := matchRetryChat(item, chats, locals); !ok || got.Peer != "channel:9" {
		t.Fatalf("retried channel using wrong peer: %q, ok=%v", got.Peer, ok)
	}
	if got, ok := matchRetryChat(item, chats[:1], locals); ok {
		t.Fatalf("missing channel was substituted with %q", got.Peer)
	}
}

func TestMatchRetryChatRejectsAmbiguousOnlineName(t *testing.T) {
	item := takapp.TaskBatchItemDTO{Name: "闪现", OnlineName: "闪现", Slug: "chat_1"}
	chats := []OnlineChat{
		{Peer: "user:1", ID: 1, Name: "闪现"},
		{Peer: "user:2", ID: 2, Name: "闪现"},
	}
	if chat, ok := matchRetryChat(item, chats, nil); ok {
		t.Fatalf("ambiguous online name must not match, got %+v", chat)
	}
}
