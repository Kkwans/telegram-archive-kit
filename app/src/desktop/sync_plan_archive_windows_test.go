package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"
	takapp "telegramarchivekit/internal/app"
)

func TestPlanStageMergesPagesWithoutReimportingKnownIDs(t *testing.T) {
	dir := t.TempDir()
	pages := map[string]string{
		"page-0.json":  `[{"id":12,"media_type":"video_file"},{"id":11,"media_type":"photo"}]`,
		"page-11.json": `[{"id":8,"text":"oldest"}]`,
	}
	for name, data := range pages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, messages, media, pending, err := assemblePlanSource(dir, OnlineChat{ID: 1, Name: "Fixture"}, []string{"video"}, []string{"4"}, map[string]bool{"11": true})
	if err != nil || messages != 2 || media != 1 || !reflect.DeepEqual(pending, []string{"12", "4"}) {
		t.Fatalf("plan source result: %d messages, %d media, %v pending: %v", messages, media, pending, err)
	}
	data, err := os.ReadFile(path)
	var export struct{ Messages []struct{ ID int } }
	if err != nil || json.Unmarshal(data, &export) != nil || len(export.Messages) != 2 || export.Messages[0].ID != 8 || export.Messages[1].ID != 12 {
		t.Fatalf("staged history did not preserve message order: %+v, %v", export, err)
	}
}

func TestInitialFullHistoryDoesNotSucceedOnUnexpectedEmptyResult(t *testing.T) {
	plan := SyncPlan{FirstScope: "all"}
	chat := OnlineChat{LastMessageID: 101827}
	if err := validateInitialPlanHistory(plan, SyncPlanTarget{}, chat, SyncPlanCheckpoint{}, nil); err == nil {
		t.Fatal("an unarchived chat with known history was accepted as complete")
	}
	if err := validateInitialPlanHistory(plan, SyncPlanTarget{}, OnlineChat{}, SyncPlanCheckpoint{}, nil); err != nil {
		t.Fatalf("an actually empty chat was rejected: %v", err)
	}
	if err := validateInitialPlanHistory(SyncPlan{FirstScope: "30d"}, SyncPlanTarget{}, chat, SyncPlanCheckpoint{}, nil); err != nil {
		t.Fatalf("a limited history scope may have no messages: %v", err)
	}
}

func TestValidateInitialPlanHistoryRequiresScanEvidence(t *testing.T) {
	plan := SyncPlan{FirstScope: "all"}
	target := SyncPlanTarget{}
	chat := OnlineChat{LastMessageID: 900}
	existing := map[string]bool{}
	empty := SyncPlanCheckpoint{}
	if err := validateInitialPlanHistory(plan, target, chat, empty, existing); err == nil {
		t.Fatal("empty initial scan was reported as success")
	}
	scanned := SyncPlanCheckpoint{Through: 899}
	if err := validateInitialPlanHistory(plan, target, chat, scanned, existing); err != nil {
		t.Fatalf("scan that saw history was rejected: %v", err)
	}
	archived := SyncPlanCheckpoint{}
	existing["1"] = true
	if err := validateInitialPlanHistory(plan, target, chat, archived, existing); err != nil {
		t.Fatalf("already archived chat was rejected: %v", err)
	}
}

func TestClassifyPartialMediaErrorPreservesMediaReasonAndCause(t *testing.T) {
	flood := &tgerr.Error{Code: 420, Message: "FLOOD_WAIT_6", Type: "FLOOD_WAIT", Argument: 6}
	partial := &takapp.PartialMediaError{Count: 1, IDs: "26", Cause: flood}
	classified := classifySyncPlanArchiveError(partial)
	var typed *syncPlanError
	if !errors.As(classified, &typed) {
		t.Fatalf("expected *syncPlanError, got %T: %v", classified, classified)
	}
	if typed.reason != SyncPlanReasonMedia {
		t.Fatalf("expected reason %q, got %q", SyncPlanReasonMedia, typed.reason)
	}
	if !strings.Contains(typed.message, "仍有 1 个媒体待补齐") || !strings.Contains(typed.message, "限流") {
		t.Fatalf("unexpected message: %q", typed.message)
	}
}

func TestUnclassifiedTargetErrorDoesNotCascadeFailRemainingTargets(t *testing.T) {
	now := time.Now()
	state := &syncPlanDiskState{}
	run := &syncRunRecord{
		SyncPlanRun: SyncPlanRun{
			ID:    "run-1",
			State: "running",
			Targets: []SyncPlanRunTarget{
				{Peer: "chat:1", Name: "ChatA", State: "running"},
				{Peer: "chat:2", Name: "ChatB", State: "queued"},
				{Peer: "chat:3", Name: "ChatC", State: "queued"},
			},
		},
	}
	applySyncRunError(state, run, &run.Targets[0], SyncPlan{ID: "plan-1"}, now, errors.New("boom: unexpected decoder error"))
	if run.Targets[0].State != "failed" {
		t.Fatalf("expected first target failed, got %q", run.Targets[0].State)
	}
	if run.Targets[0].Message != "boom: unexpected decoder error" {
		t.Fatalf("expected real error message preserved, got %q", run.Targets[0].Message)
	}
	if run.Targets[1].State != "queued" || run.Targets[2].State != "queued" {
		t.Fatalf("remaining targets must stay queued, got %q and %q", run.Targets[1].State, run.Targets[2].State)
	}
	if run.State != "queued" {
		t.Fatalf("expected run to advance to queued for remaining targets, got %q", run.State)
	}
}
