package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSkippedMediaFiltersPlannedAndRestores(t *testing.T) {
	a := integrityApp(t)
	slug := "chat_skip"
	if err := os.MkdirAll(a.workspaceDir(slug), 0755); err != nil {
		t.Fatal(err)
	}
	integrityFile(t, a.workspaceMetaPath(slug), `{"slug":"chat_skip","chat":{"id":"99","name":"Skip Test"}}`)
	integrityFile(t, a.sourcePath(slug), `{"id":99,"messages":[
		{"id":101,"media_type":"video_file","file":"a.mp4","file_size":500},
		{"id":102,"media_type":"photo","photo":"b.jpg","file_size":200}
	]}`)

	f := &Facade{a: a}
	report, err := f.PendingMediaList(slug, "")
	if err != nil {
		t.Fatalf("PendingMediaList failed: %v", err)
	}
	if len(report.Pending) != 2 || len(report.Skipped) != 0 {
		t.Fatalf("expected 2 pending and 0 skipped, got %+v", report)
	}

	report, err = f.SkipMediaItems(slug, []SkippedMediaEntry{
		{ID: "101", Name: "a.mp4", Kind: "video", Size: 500, Reason: "单文件持续返回限流"},
	}, "")
	if err != nil {
		t.Fatalf("SkipMediaItems failed: %v", err)
	}
	if len(report.Pending) != 1 || report.Pending[0].ID != "102" || len(report.Skipped) != 1 {
		t.Fatalf("unexpected report after skip: %+v", report)
	}

	// plannedMissingIDsProgress must omit skipped ID 101 so runs finish cleanly.
	ids, err := a.plannedMissingIDsProgress(context.Background(), slug, PlannedArchiveInput{
		MediaKinds:     []string{"image", "video"},
		IncludeHistory: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{"102"}) {
		t.Fatalf("expected only [102] after skipping 101, got %v", ids)
	}

	// Verify skipped-media.json exists under the workspace dir.
	if _, err := os.Stat(filepath.Join(a.workspaceDir(slug), skippedMediaFileName)); err != nil {
		t.Fatalf("expected skipped-media.json persisted: %v", err)
	}

	// Restore 101 and verify it becomes pending again.
	report, err = f.RestoreSkippedMedia(slug, []string{"101"}, "")
	if err != nil {
		t.Fatalf("RestoreSkippedMedia failed: %v", err)
	}
	if len(report.Pending) != 2 || len(report.Skipped) != 0 {
		t.Fatalf("expected 2 pending and 0 skipped after restore, got %+v", report)
	}
}
