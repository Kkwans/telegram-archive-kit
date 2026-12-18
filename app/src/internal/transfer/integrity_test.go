package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putFile(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func checkContent(t *testing.T, dir, name, want string) {
	t.Helper()
	v, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || string(v) != want {
		t.Fatalf("%s: got %q, want %q, err=%v", name, v, want, err)
	}
}
func TestMoveConflictPreservesBothFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	putFile(t, src, "a", "one")
	putFile(t, dst, "a", "two")
	if _, err := DirIncremental(context.Background(), src, dst, true, nil); err == nil {
		t.Error("different files treated as identical")
	}
	checkContent(t, src, "a", "one")
	checkContent(t, dst, "a", "two")
}
func TestTransferPreservesExistingDestinationOnFailure(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	putFile(t, src, "a", "new content")
	putFile(t, dst, "a.tak-part", "other")
	if err := os.Mkdir(filepath.Join(dst, "a"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := DirIncremental(context.Background(), src, dst, false, nil); err == nil {
		t.Error("replaced directory with file")
	}
	checkContent(t, dst, "a.tak-part", "other")
	if st, err := os.Stat(filepath.Join(dst, "a")); err != nil || !st.IsDir() {
		t.Fatal("lost old directory")
	}
}
func TestMoveRejectsNestedDestination(t *testing.T) {
	src := t.TempDir()
	putFile(t, src, "a", "data")
	if _, err := DirIncremental(context.Background(), src, filepath.Join(src, "nested"), true, nil); err == nil {
		t.Error("overlap accepted")
	}
	checkContent(t, src, "a", "data")
}
func TestMoveCancellationAndSourceChangesBeforeCleanup(t *testing.T) {
	for _, scenario := range []string{"cancel", "new-file", "modified", "destination-missing", "destination-replaced"} {
		t.Run(scenario, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			putFile(t, src, "a", "original")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := DirIncremental(ctx, src, dst, true, func(p Progress) {
				if p.Stage != "复制完成，正在清理源目录" {
					return
				}
				switch scenario {
				case "cancel":
					cancel()
				case "new-file":
					putFile(t, src, "added", "late")
				case "modified":
					putFile(t, src, "a", "new and longer")
				case "destination-replaced":
					putFile(t, dst, "a", "replaced")
					later := time.Now().Add(time.Minute)
					if err := os.Chtimes(filepath.Join(dst, "a"), later, later); err != nil {
						t.Fatal(err)
					}
				case "destination-missing":
					if err := os.Remove(filepath.Join(dst, "a")); err != nil {
						t.Fatal(err)
					}
				}
			})
			if err == nil {
				t.Error("move silently lost a changed file or ignored cancellation")
			}
			switch scenario {
			case "new-file":
				checkContent(t, src, "added", "late")
				checkContent(t, src, "a", "original")
			case "modified":
				checkContent(t, src, "a", "new and longer")
			default:
				checkContent(t, src, "a", "original")
			}
			if scenario == "cancel" && !errors.Is(err, context.Canceled) {
				t.Error("expected cancellation")
			}
		})
	}
}
func TestMoveReusesOnlyIdenticalFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	putFile(t, src, "a", "same")
	putFile(t, dst, "a", "same")
	putFile(t, src, "b", "new")
	res, err := DirIncremental(context.Background(), src, dst, true, nil)
	if err != nil || res.Skipped != 1 || res.Copied != 1 {
		t.Fatalf("move: %+v %v", res, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source directory remained")
	}
	checkContent(t, dst, "a", "same")
	checkContent(t, dst, "b", "new")
}
