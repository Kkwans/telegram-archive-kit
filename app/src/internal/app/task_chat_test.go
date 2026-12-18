package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTaskChatSummaryFallbackAfterZeroFilledHistory(t *testing.T) {
	dir := t.TempDir()
	a := &App{ConfigDir: dir, Settings: Settings{LibraryRoot: t.TempDir()}}
	f := &Facade{a: a}
	task := f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: "plan", PlanRunID: "run", Chat: "same"})
	task.setWorkspace("original", Chat{ID: "77", Type: "private_group"})
	task.finish(nil)
	f.saveTasks()
	path := f.taskStorePath()
	if err := os.WriteFile(path, make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	loaded := &Facade{a: a}
	loaded.loadTasks()
	got, err := loaded.TaskDetail(task.snapshot().ID)
	if err != nil || got.ChatID != "77" || got.ChatType != "private_group" || got.Slug != "original" || got.LibraryKey != f.LibraryKey() || got.RecordsComplete {
		t.Fatalf("missing or incorrect summary: %+v %v", got.TaskDTO, err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, make([]byte, 4096)) {
		t.Fatal("reading a damaged history must not replace it")
	}
	if err := loaded.DeleteTask(got.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	next := &Facade{a: a}
	next.loadTasks()
	if len(next.Tasks()) != 0 {
		t.Fatal("a deleted task returned from the backup")
	}
}
func TestTaskChatFallbackDoesNotInventTaskRecords(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tasks.json")
	if err := os.WriteFile(path, make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	f := &Facade{a: &App{ConfigDir: root}}
	f.loadTasks()
	if len(f.Tasks()) != 0 {
		t.Fatal("unexpected restored tasks")
	}
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Fatal("created invalid backup")
	}
}
func TestTaskChatBatchIdentitySurvivesRestart(t *testing.T) {
	a := &App{ConfigDir: t.TempDir(), Settings: Settings{LibraryRoot: t.TempDir()}}
	f := &Facade{a: a}
	task := f.createTaskRecord(TaskDTO{Kind: "sync-all"})
	task.setBatch([]TaskBatchItemDTO{{Name: "same"}, {Name: "same"}})
	task.updateBatchItem(0, BatchItemUpdate{Slug: "first", ChatID: "42", ChatType: "private_group"})
	task.updateBatchItem(1, BatchItemUpdate{Slug: "second", ChatID: "42", ChatType: "personal_chat"})
	task.finish(nil)
	f.saveTasks()
	loaded := &Facade{a: a}
	loaded.loadTasks()
	d, err := loaded.TaskDetail(task.snapshot().ID)
	if err != nil || len(d.Batch) != 2 || d.Batch[0].ChatType != "private_group" || d.Batch[1].ChatType != "personal_chat" || d.Batch[0].ChatID != "42" {
		t.Fatalf("batch identity lost: %+v %v", d.Batch, err)
	}
}
