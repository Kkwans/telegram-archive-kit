package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMediaIndexScriptCaptions(t *testing.T) {
	const (
		album   = "9223372036854775806"
		caption = "第一行\n第二行 <>&"
	)
	photo := Media{Kind: "image", Name: "图片.jpg", Path: "_media/opaque", Thumb: "_media/preview", Size: 42}
	video := Media{Kind: "video", Name: "视频.mp4", Path: "media/视频.mp4", Duration: 120}
	msg := func(id, group, body string) Message {
		return Message{ID: id, TS: 1000, From: "作者", FromID: "author1", GroupedID: group, Text: body, Media: []Media{photo}}
	}
	arc := &Archive{Messages: []Message{
		msg("1", album, ""),
		msg("2", album, caption),
		msg("3", album, ""),
		msg("4", album, ""),
		msg("5", "", ""),
		msg("6", "multi", "第一张"),
		msg("7", "multi", ""),
		msg("8", "multi", "第三张"),
		msg("9", "0", "非相册"),
		msg("10", "0", ""),
		msg("11", album, "服务消息"),
	}}
	arc.Messages[1].Media = append(arc.Messages[1].Media, video)
	arc.Messages[2].FromID = "author2"
	arc.Messages[3].TS = 1601
	arc.Messages[10].Type = "service"
	script, err := MediaIndexScript(arc)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "window.__TAK_MEDIA__ = "
	payload := strings.TrimSuffix(strings.TrimPrefix(string(script), prefix), ";\n")
	var rows []struct {
		ID, Album, Author, Path, Name, Kind, Thumb string
		Caption                                    *string
		TS, Page, Size, Dur                        int
	}
	if err := json.Unmarshal([]byte(payload), &rows); err != nil {
		t.Fatal(err)
	}
	ids := []string{"1", "2", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	want := []string{caption, caption, caption, "", "", "", "第一张", "", "第三张", "非相册", ""}
	if len(rows) != len(ids) {
		t.Fatalf("got %d media rows, want %d", len(rows), len(ids))
	}
	for i, row := range rows {
		if row.ID != ids[i] || row.Caption == nil || *row.Caption != want[i] || row.Author != "作者" || row.Page != 1 {
			t.Errorf("row %d = %+v, want message %s and caption %q", i, row, ids[i], want[i])
		}
	}
	if rows[0].Album != album || rows[5].Album != "" || rows[9].Album != "" {
		t.Error("album identity lost or inferred")
	}
	if r := rows[0]; r.Path != photo.Path || r.Name != photo.Name || r.Kind != photo.Kind || r.Thumb != photo.Thumb || r.Size != 42 || r.TS != 1000 {
		t.Errorf("published media fields changed: %+v", r)
	}
	if r := rows[2]; r.Path != video.Path || r.Kind != video.Kind || r.Dur != video.Duration {
		t.Errorf("offline media fields changed: %+v", r)
	}
}
