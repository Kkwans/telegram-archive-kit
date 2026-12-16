package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Exercise real import, scan, thumbnail generation, persistence and HTML rendering.
// Replace only Telegram I/O: one photo reaches disk, the next never arrives.
func TestInterruptedDownloadsPublishCompletedMedia(t *testing.T) {
	for _, mode := range []string{"failure", "stop", "plan-skip", "bulk-stop"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			a := &App{Settings: defaultSettings(), ConfigDir: dir, ConfigPath: filepath.Join(dir, "config.json")}
			a.Settings.LibraryRoot = t.TempDir()
			a.Settings.DownloadEngine = "native"
			f := &Facade{a: a}
			if err := f.AcquireLibraryLock(); err != nil {
				t.Fatal(err)
			}
			defer f.ReleaseLibraryLock()
			library, err := f.RegisterCurrentLibrary()
			if err != nil {
				t.Fatal(err)
			}
			var jpg bytes.Buffer
			if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 100, 100)), nil); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(dir, "incoming.json")
			raw := fmt.Sprintf(`{"id":99,"name":"Demo","type":"private_group","messages":[{"id":7,"type":"message","date":"2026-11-01T12:00:00","photo":"photos/p.jpg","file_size":%d},{"id":8,"type":"message","date":"2026-11-01T12:01:00","photo":"photos/q.jpg","file_size":%d}]}`, jpg.Len(), jpg.Len())
			if err := os.WriteFile(src, []byte(raw), 0644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := make(chan struct{}, 1)
			a.nativeDownloader = func(c context.Context, r NativeDownloadRequest) error {
				if err := os.WriteFile(filepath.Join(r.MediaDir, "99_7_p.jpg"), jpg.Bytes(), 0644); err != nil {
					return err
				}
				ready <- struct{}{}
				if mode == "failure" {
					return errors.New("fixture download failure")
				}
				if mode == "plan-skip" {
					cancel()
				}
				select {
				case <-c.Done():
					return c.Err()
				case <-time.After(10 * time.Second):
					return errors.New("no stop signal")
				}
			}
			var slug, id string
			if mode == "plan-skip" {
				result, err := f.RunPlannedArchive(ctx, library, "plan", "run", "Demo", "Demo", "", func(taskID string) error { id = taskID; return nil }, func(context.Context, func(PreparationProgress)) (PlannedArchiveInput, error) {
					return PlannedArchiveInput{ChatID: "99", ChatType: "private_group", Source: src, IncludeHistory: true, MediaKinds: []string{"image"}}, nil
				}, func(PlannedArchiveResult) error { return nil })
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("plan cancellation: %v", err)
				}
				slug = result.Slug
			} else {
				meta, _, err := a.importResultJSONMode(src, mode == "bulk-stop")
				if err != nil {
					t.Fatal(err)
				}
				slug = meta.Slug
				if mode == "bulk-stop" {
					id, err = f.StartSyncAllMissing()
				} else {
					id, err = f.StartOneClick(slug)
				}
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatalf("worker not reached: %+v", f.Tasks())
				}
				if mode != "failure" {
					if ok, err := f.StopTask(id); !ok || err != nil {
						t.Fatalf("stop: %v", err)
					}
				}
			}
			want := "stopped"
			if mode == "failure" {
				want = "failed"
			}
			waitTaskState(t, f, id, want)
			if !f.waitForWebWorker(context.Background()) {
				t.Fatal("worker still active")
			}
			arc, err := a.readBuiltArchive(slug)
			if err != nil {
				t.Fatal(err)
			}
			if len(arc.Missing) != 1 || len(arc.Messages[0].Media) != 1 {
				t.Fatalf("unexpected archive: %+v", arc.Stats)
			}
			thumb := arc.Messages[0].Media[0].Thumb
			if thumb == "" {
				t.Fatal("missing cover")
			}
			for _, name := range []string{thumb, "messages.html", "strict-messages.html", "data/media-index.js", "data/search-index.js", "data/date-index.js", "archive-report.json", "../../library.json"} {
				if st, err := os.Stat(filepath.Join(a.workspaceDir(slug), name)); err != nil || st.Size() == 0 {
					t.Fatalf("missing %s: %v", name, err)
				}
			}
		})
	}
}

func (f *Facade) waitForWebWorker(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for f.Running() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
	f.taskSaveMu.Lock()
	f.taskSaveMu.Unlock()
	return true
}

func TestMissingProgressReportsRealSourceCounts(t *testing.T) {
	a := &App{Settings: defaultSettings(), ConfigDir: t.TempDir()}
	a.Settings.LibraryRoot = t.TempDir()
	src := filepath.Join(t.TempDir(), "result.json")
	data := []byte(`{"id":91,"name":"demo","messages":[{"id":1,"type":"message","text":"no media"},{"id":2,"type":"message","photo":"x.jpg"},{"id":3,"type":"message","photo":"y.jpg"}]}`)
	if err := os.WriteFile(src, data, 0644); err != nil {
		t.Fatal(err)
	}
	meta, _, err := a.importResultJSONMode(src, false)
	if err != nil {
		t.Fatal(err)
	}
	var reports []PreparationProgress
	n, _, err := a.generateMissingProgress(context.Background(), meta.Slug, map[string]bool{"3": true}, 90, func(p PreparationProgress) { reports = append(reports, p) })
	if err != nil || n != 1 || len(reports) < 2 {
		t.Fatalf("plan: %d reports=%+v err=%v", n, reports, err)
	}
	first, last := reports[0], reports[len(reports)-1]
	if first.Total != 3 || first.Done != 1 || last.Done != 3 || last.Total != 3 || last.End != 99 {
		t.Fatalf("counts should reflect input rows, not missing media: %+v", reports)
	}
}

func TestImportPreservesUnreadableHistory(t *testing.T) {
	a := &App{Settings: defaultSettings(), ConfigDir: t.TempDir()}
	a.Settings.LibraryRoot = t.TempDir()
	src := filepath.Join(t.TempDir(), "result.json")
	if err := os.WriteFile(src, []byte(`{"name":"test","id":42,"messages":[{"type":"message","id":1,"text":"new"}]}`), 0644); err != nil {
		t.Fatal(err)
	}
	meta, _, err := a.importResultJSONMode(src, false)
	if err != nil {
		t.Fatal(err)
	}
	dst := a.sourcePath(meta.Slug)
	for _, original := range []string{"{broken", "not-json", `{"id":43,"messages":[{"id":2}]}`} {
		if err := os.WriteFile(dst, []byte(original), 0644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.importResultJSONMode(src, false); err == nil {
			t.Fatal("unsafe merge accepted")
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != original {
			t.Fatalf("original changed: %q %v", got, err)
		}
	}
}
