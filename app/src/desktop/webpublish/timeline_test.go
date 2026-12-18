package webpublish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"telegramarchivekit/internal/model"
)

func TestReaderTimelinePublishesOnlyDisplayFields(t *testing.T) {
	library := t.TempDir()
	ws := filepath.Join(library, "chats", "one")
	messages := []model.Message{
		{ID: "7", Type: "service", TS: 1700000000, Text: "更改了群组名称"},
		{
			ID: "8", Type: "message", Date: "2023-11-14T22:13:21Z", TS: 1700000001,
			Edited: "2023-11-14T22:15:00Z", EditedTS: 1700000100,
			From: "小张", FromID: "private-user-id", Text: "🌱原文和链接</script>",
			Entities: []model.Entity{
				{Type: "custom_emoji", Text: "🌱", Href: "file:///private-emoji"},
				{Type: "bold", Text: "原文"},
				{Type: "text_link", Text: "和", Href: "javascript:void(0)"},
				{Type: "text_link", Text: "链接", Href: "https://example.org/"},
				{Type: "plain", Text: "</script>"},
			},
			ReplyTo: "7", ForwardedFrom: "转发来源", ViaBot: "example_bot", GroupedID: "456",
			SourceIDs: []string{"private-source"}, Views: 11, Reactions: []model.Reaction{{Emoji: "⭐", Count: 3}},
			MediaType: "video_file", ExpectedMedia: true, ExpectedSize: 999,
			Media: []model.Media{
				{Path: "media/real.mp4", Thumb: "thumbs/preview.jpg", Name: `C:\private-dir\片段.mp4`, Kind: "video", Size: 4, Duration: 12, Ext: "private-ext"},
				{Path: "source/result.json", Name: "private-file", Kind: "file"},
			},
		},
		{ID: "9", Type: "message", From: "小张", GroupedID: "456", TS: 1700000002,
			Media: []model.Media{{Path: "media/still.jpg", Thumb: "source/private-preview.jpg", Name: "still.jpg", Kind: "image"}}},
		{ID: "10", Type: "message", From: "小张", ExpectedMedia: true, TS: 1700000003,
			Media: []model.Media{{Path: "file:///private-local.png", Name: "private-local.png", Kind: "image"}}},
	}
	data, err := json.Marshal(model.Archive{
		Chat: model.Chat{Name: "公开", ID: "private-chat-id"}, Messages: messages, Unmatched: []string{"private-unmatched"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixtureFile(t, filepath.Join(ws, "data", "archive-data.js"), append(append([]byte("window.__TAK_CHAT_DATA__ = "), data...), ';'))
	fixtureFile(t, filepath.Join(ws, "data", "timeline.js"), []byte("private-untrusted-file"))
	fixtureFile(t, filepath.Join(ws, "media", "real.mp4"), []byte("clip"))
	fixtureFile(t, filepath.Join(ws, "thumbs", "preview.jpg"), []byte("preview"))
	writeArchive(t, filepath.Join(library, "chats", "hidden"), "隐藏", "private-hidden", nil)
	fixtureJSON(t, filepath.Join(library, "library.json"), model.LibraryManifest{Chats: []model.LibraryChat{
		{Slug: "one", ID: "private-chat-id", Name: "公开", DataScript: "chats/one/data/archive-data.js"},
		{Slug: "hidden", ID: "2", Name: "隐藏", DataScript: "chats/hidden/data/archive-data.js"},
	}})
	catalog, err := ReadCatalog(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	site := NewSite(library)
	defer site.Close()
	scope := Scope{Chats: []Selection{{"one", "private-chat-id"}}}
	const route = "/chats/one/data/timeline.js"
	site.Publish(catalog, scope, "classic", "gallery")
	get(t, site, route, 404, "")
	get(t, site, "/chats/one/messages.html", 200, "")
	before := site.cache
	site.Publish(catalog, scope, "reader", "gallery")
	get(t, site, "/chats/hidden/data/timeline.js", 404, "")
	get(t, site, "/chats/one/data/archive-data.js", 404, "")
	res := get(t, site, route, 200, "")
	if !strings.HasPrefix(res.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(res.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("incorrect timeline headers: %v", res.Header())
	}
	const prefix = "window.__TAK_TIMELINE__ = "
	body := res.Body.String()
	if !strings.HasPrefix(body, prefix) || !strings.HasSuffix(body, ";\n") {
		t.Fatal("unexpected timeline wrapper")
	}
	for _, token := range []string{"private-", "javascript:", "file://", "</script>", "media/real.mp4", "thumbs/preview.jpg", "from_id", "source_ids", "expected_size"} {
		if strings.Contains(body, token) {
			t.Errorf("timeline exposes %q", token)
		}
	}
	var rows []model.Message
	if err := json.Unmarshal([]byte(body[len(prefix):len(body)-2]), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(messages) || len(rows[1].Media) != 1 || len(rows[2].Media) != 1 {
		t.Fatal("expected individual album messages with only authorized media")
	}
	file := rows[1].Media[0]
	for ref, want := range map[string]string{file.Path: "clip", file.Thumb: "preview"} {
		if !mediaPattern.MatchString(ref) || get(t, site, "/chats/one/"+ref, 200, "").Body.String() != want {
			t.Errorf("unusable media handle for %q", want)
		}
	}
	if !mediaPattern.MatchString(rows[2].Media[0].Path) || rows[2].Media[0].Thumb != "" {
		t.Fatal("unsafe second album preview")
	}
	want := &messages[1]
	want.FromID, want.SourceIDs, want.ExpectedSize = "", nil, 0
	want.Entities[0].Href = ""
	want.Entities[2] = model.Entity{Type: "plain", Text: "和"}
	want.Media = []model.Media{{Path: file.Path, Thumb: file.Thumb, Name: "片段.mp4", Kind: "video", Size: 4, Duration: 12}}
	messages[2].Media[0].Path, messages[2].Media[0].Thumb = rows[2].Media[0].Path, ""
	messages[3].Media = nil
	if !reflect.DeepEqual(rows, messages) {
		t.Fatalf("timeline changed display data or order: %+v", rows)
	}
	content := site.entries["one"].content
	if content == nil || site.cache != before+cap(content.timeline) || len(content.timeline) != len(body) {
		t.Fatal("reader timeline not charged to the chat cache")
	}
	head := httptest.NewRecorder()
	site.ServeHTTP(head, httptest.NewRequest(http.MethodHead, route, nil))
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
		t.Fatal("HEAD must report the script length without a response body")
	}
	post := httptest.NewRecorder()
	site.ServeHTTP(post, httptest.NewRequest(http.MethodPost, route, nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatal("timeline must be read-only")
	}
	site.Publish(catalog, scope, "gallery")
	get(t, site, route, 404, "")
	get(t, site, "/chats/one/data/media-index.js", 200, "")
	site.Publish(catalog, Scope{Chats: []Selection{{"one", "wrong-id"}}}, "reader")
	get(t, site, route, 404, "")
	get(t, site, "/chats/one/"+file.Path, 404, "")
	if site.cache != 0 {
		t.Fatal("revocation must release cached timeline data")
	}
}

func TestReaderTimelineEmptyAndCanceled(t *testing.T) {
	body, err := timelineScript(context.Background(), nil)
	if err != nil || string(body) != "window.__TAK_TIMELINE__ = [];\n" {
		t.Fatalf("empty timeline: %q, %v", body, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if body, err := timelineScript(ctx, []model.Message{{ID: "1"}}); err != context.Canceled || body != nil {
		t.Fatal("canceled projection must not return partial data")
	}
}
