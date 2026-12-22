package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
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

func TestSkippedMediaConcurrentSkipsDoNotLoseEntries(t *testing.T) {
	a := integrityApp(t)
	slug := "chat_skip_concurrent"
	if err := os.MkdirAll(a.workspaceDir(slug), 0755); err != nil {
		t.Fatal(err)
	}
	integrityFile(t, a.workspaceMetaPath(slug), `{"slug":"chat_skip_concurrent","chat":{"id":"100","name":"Concurrent Skip"}}`)
	integrityFile(t, a.sourcePath(slug), `{"id":100,"messages":[
		{"id":1,"media_type":"photo","photo":"1.jpg","file_size":10},
		{"id":2,"media_type":"photo","photo":"2.jpg","file_size":10},
		{"id":3,"media_type":"photo","photo":"3.jpg","file_size":10},
		{"id":4,"media_type":"photo","photo":"4.jpg","file_size":10},
		{"id":5,"media_type":"photo","photo":"5.jpg","file_size":10},
		{"id":6,"media_type":"photo","photo":"6.jpg","file_size":10}
	]}`)

	f := &Facade{a: a}
	const count = 6
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 1; i <= count; i++ {
		id := strconv.Itoa(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.SkipMediaItems(slug, []SkippedMediaEntry{{ID: id, Name: id + ".jpg", Kind: "image", Size: 10}}, "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SkipMediaItems failed: %v", err)
		}
	}
	saved := a.readSkippedMedia(slug)
	if len(saved) != count {
		t.Fatalf("expected all %d skipped entries preserved, got %d: %+v", count, len(saved), saved)
	}
}
