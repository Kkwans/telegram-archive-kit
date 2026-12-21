package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBackgroundTaskLifecycle(t *testing.T) {
	f := &Facade{}
	id := f.startTask("test", "测试任务", func(task *backgroundTask) error {
		task.update(45, "处理中")
		return nil
	})
	if id == "" {
		t.Fatal("expected task id")
	}
	var last TaskDTO
	for i := 0; i < 100; i++ {
		last = f.Tasks()[0]
		if last.State != "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if last.State != "done" || last.Percent != 100 {
		t.Fatalf("unexpected final task: %#v", last)
	}
	f.ClearFinishedTasks()
	if got := len(f.Tasks()); got != 0 {
		t.Fatalf("finished tasks must be cleared, got %d", got)
	}
}

func TestTaskDetailKeepsRecordedDownloadConfig(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir(), Settings: defaultSettings()}}
	task := f.createTask("sync-plan", "计划同步", "测试")
	task.setTransferConfig(Settings{Concurrent: 3, Threads: 6, StallTimeoutSeconds: 90, TransferAdjustment: "decrease"})
	task.updateDownload(DownloadSnapshot{Concurrent: 2})
	task.pause()
	legacy := f.createTask("sync", "下载聊天", "旧任务")
	legacy.finish(nil)
	f.saveTasks()
	reloaded := &Facade{a: f.a}
	reloaded.loadTasks()
	got, err := reloaded.TaskDetail(task.snapshot().ID)
	if err != nil || got.Concurrent != 2 || got.Threads != 6 || got.StallTimeoutSeconds != 90 || got.TransferAdjustment != "decrease" {
		t.Fatalf("task settings after reload: %+v, %v", got, err)
	}
	old, err := reloaded.TaskDetail(legacy.snapshot().ID)
	if err != nil || old.Concurrent != 0 || old.Threads != 0 || old.StallTimeoutSeconds != 0 || old.TransferAdjustment != "" {
		t.Fatalf("unexpected settings on legacy record: %+v, %v", old, err)
	}
}

func TestLoadTasksKeepsPausedPlanTasksForSameChat(t *testing.T) {
	config := t.TempDir()
	f := &Facade{a: &App{ConfigDir: config}}
	for _, id := range []string{"first", "second"} {
		task := f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: id, PlanRunID: id, Title: id, Chat: "Chat"})
		task.setSlug("same-chat")
		task.pause()
	}
	f.saveTasks()
	recovered := &Facade{a: &App{ConfigDir: config}}
	recovered.loadTasks()
	if len(recovered.tasks) != 2 {
		t.Fatalf("paused plan tasks were deduplicated: %d", len(recovered.tasks))
	}
}

func TestPausePlanTaskOnlyPausesMatchingOperation(t *testing.T) {
	f := &Facade{}
	task := f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: "plan", PlanRunID: "run", Title: "Scheduled", Chat: "Chat"})
	op := &desktopOp{task: task, cancel: func() {}}
	f.op = op
	if f.PausePlanTask("plan", "run", "another-task") {
		t.Fatal("mismatched task was paused")
	}
	if op.paused {
		t.Fatal("mismatched task changed operation state")
	}
	if !f.PausePlanTask("plan", "run", task.snapshot().ID) || !op.paused {
		t.Fatal("matching plan task was not paused")
	}
}

func TestPlanBuildProgressDoesNotOverwriteDownloadPercent(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: "plan", PlanRunID: "run", Title: "Scheduled", Chat: "Chat"})
	task.update(12, "正在下载")
	f.op = &desktopOp{task: task, cancel: func() {}}
	f.send("tak:operation", OperationDTO{OpID: "op", Phase: "build", Stage: "步骤 8/8 · 保存统计", Current: 7, Total: 8})
	got := task.snapshot()
	if got.Percent != 12 {
		t.Fatalf("build progress overwrote download percent: %d", got.Percent)
	}
	if !strings.Contains(got.Detail, "步骤 8/8") {
		t.Fatalf("build stage missing from task detail: %q", got.Detail)
	}
}

func TestRecoveredRunningTaskClearsLiveSpeed(t *testing.T) {
	config := t.TempDir()
	f := &Facade{a: &App{ConfigDir: config}}
	task := f.createTask("sync-plan", "计划任务", "聊天")
	task.updateDownload(DownloadSnapshot{SpeedNow: 4096, Bytes: 1024, ElapsedMs: 1000})
	f.saveTasks()
	recovered := &Facade{a: &App{ConfigDir: config}}
	recovered.loadTasks()
	tasks := recovered.Tasks()
	if len(tasks) != 1 || tasks[0].State != "failed" || tasks[0].SpeedNow != 0 {
		t.Fatalf("unexpected recovered task: %#v", tasks)
	}
}

func TestDownloadTaskHistoryPersists(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTask("sync", "同步聊天：测试", "测试")
	task.setSlug("chat-test")
	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Percent: 25, Done: 1, Total: 4,
		SpeedNow: 1024, SpeedAvg: 900, SpeedPeak: 1200, Bytes: 4096, ElapsedMs: 2000, ETAMs: 3000,
		Active:    []TaskProgress{{ID: "2", Name: "clip.mp4", Kind: "video", Percent: 42, Transferred: 512, Expected: 1024, Speed: 512, ETAMs: 1500}},
		Completed: []TaskProgress{{ID: "1", Name: "photo.jpg", Kind: "image", Done: true, Percent: 100, Expected: 2048, Transferred: 2048, ElapsedMs: 800}},
	})
	task.mu.Lock()
	task.lastSampleAt = time.Now().Add(-2 * time.Second)
	task.mu.Unlock()
	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Percent: 50, Done: 2, Total: 4,
		SpeedNow: 2048, SpeedAvg: 1500, SpeedPeak: 2048, Bytes: 8192, ElapsedMs: 4000, ETAMs: 3000,
		Active:    []TaskProgress{{ID: "3", Name: "song.mp3", Kind: "audio", Percent: 10, Transferred: 64, Expected: 640, Speed: 128, ETAMs: 1200}},
		Completed: []TaskProgress{{ID: "1", Name: "photo.jpg", Kind: "image", Done: true, Percent: 100, Expected: 2048, Transferred: 2048, ElapsedMs: 800}},
	})
	running, err := f.TaskDetail(task.snapshot().ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(running.Active) != 1 || running.Active[0].Name != "song.mp3" || running.ETAMs != 3000 || running.SpeedNow != 2048 {
		t.Fatalf("unexpected active media: %#v", running)
	}
	task.finish(nil)
	f.saveTasks()

	detail, err := f.TaskDetail(task.snapshot().ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "done" || detail.AvgSpeed != 1500 || detail.PeakSpeed != 2048 || detail.SpeedNow != 0 {
		t.Fatalf("unexpected detail: %#v", detail)
	}
	if len(detail.Series) < 2 {
		t.Fatalf("expected persisted speed samples, got %d", len(detail.Series))
	}
	if len(detail.Active) != 0 || len(detail.Completed) != 1 || detail.Completed[0].Name != "photo.jpg" {
		t.Fatalf("unexpected media lists: active=%#v completed=%#v", detail.Active, detail.Completed)
	}
	f2 := &Facade{a: &App{ConfigDir: f.a.ConfigDir}}
	f2.loadTasks()
	d2, err := f2.TaskDetail(detail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d2.Series) < 2 || d2.Slug != "chat-test" {
		t.Fatalf("history not restored: %#v", d2)
	}
	if len(d2.Completed) != 1 || d2.Completed[0].Name != "photo.jpg" {
		t.Fatalf("media history not restored: %#v", d2.Completed)
	}
}

func TestCompletedTaskBackfillsRecentWorkspaceMedia(t *testing.T) {
	root := t.TempDir()
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	f.a.Settings.LibraryRoot = root
	task := f.createTask("sync", "同步聊天：旧任务", "旧任务")
	task.setSlug("chat-old")
	task.finish(nil)

	mediaDir := filepath.Join(root, "chats", "chat-old", "media")
	if err := os.MkdirAll(mediaDir, 0755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(mediaDir, "old.jpg")
	newer := filepath.Join(mediaDir, "newer.mp4")
	if err := os.WriteFile(old, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte("newer!"), 0644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(old, now.Add(-time.Hour), now.Add(-time.Hour))
	_ = os.Chtimes(newer, now, now)

	detail, err := f.TaskDetail(task.snapshot().ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Completed) != 2 {
		t.Fatalf("expected backfilled media, got %#v", detail.Completed)
	}
	if detail.Completed[0].Name != "newer.mp4" || detail.Completed[0].Expected != 6 {
		t.Fatalf("unexpected backfill order: %#v", detail.Completed)
	}
	if detail.Completed[1].Name != "old.jpg" || detail.Completed[1].Kind != "image" {
		t.Fatalf("unexpected backfill entry: %#v", detail.Completed[1])
	}
}

func TestTaskKeepsCompletedRecordsAcrossPasses(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{State: "running"}}
	task.updateDownload(DownloadSnapshot{Pass: 1, Completed: []TaskProgress{
		{ID: "2", Name: "two.jpg", Done: true},
		{ID: "1", Name: "one.jpg", Done: true},
	}})
	task.updateDownload(DownloadSnapshot{Pass: 2, Completed: []TaskProgress{
		{ID: "3", Name: "three.jpg", Done: true},
		{ID: "2", Name: "two.jpg", Done: true},
	}})
	detail := task.detail()
	if len(detail.Completed) != 3 {
		t.Fatalf("completed records = %#v", detail.Completed)
	}
	if detail.Completed[0].ID != "3" || detail.Completed[1].ID != "2" || detail.Completed[2].ID != "1" {
		t.Fatalf("completed order = %#v", detail.Completed)
	}
}

func TestTaskFinishUsesActiveElapsed(t *testing.T) {
	task := &backgroundTask{
		dto:          TaskDTO{State: "running", StartedAt: time.Now().Add(-10 * time.Second).UnixMilli(), ElapsedMs: 10},
		activeBaseMs: 10,
		activeSince:  time.Now().Add(-500 * time.Millisecond),
	}
	task.finish(nil)
	if task.dto.ElapsedMs < 500 || task.dto.ElapsedMs > 2000 {
		t.Fatalf("active elapsed = %d", task.dto.ElapsedMs)
	}
	if task.dto.ElapsedMs >= task.dto.FinishedAt-task.dto.StartedAt {
		t.Fatalf("paused/outside time leaked into elapsed: %d", task.dto.ElapsedMs)
	}
}

func TestTaskStopIsDistinctFromFailure(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{State: "paused", StartedAt: 1000, ElapsedMs: 800}}
	task.stop()
	if task.dto.State != "stopped" || task.dto.Error == "" {
		t.Fatalf("stop state = %#v", task.dto)
	}
	if task.dto.ElapsedMs != 800 {
		t.Fatalf("stop lost elapsed: %d", task.dto.ElapsedMs)
	}
}

func TestTaskResumeKeepsAccumulatedActiveTime(t *testing.T) {
	task := &backgroundTask{
		dto:          TaskDTO{State: "paused", StartedAt: time.Now().Add(-30 * time.Second).UnixMilli(), ElapsedMs: 1200, FinishedAt: time.Now().UnixMilli()},
		activeBaseMs: 1200,
	}
	if !task.resume() {
		t.Fatal("paused task should resume")
	}
	if task.dto.State != "running" || task.dto.FinishedAt != 0 {
		t.Fatalf("resume state = %#v", task.dto)
	}
	task.pause()
	if task.dto.ElapsedMs < 1200 {
		t.Fatalf("accumulated active time lost: %d", task.dto.ElapsedMs)
	}
}

func TestTaskPauseAndPartialKeepProgress(t *testing.T) {
	paused := &backgroundTask{dto: TaskDTO{State: "running", StartedAt: 1000, Percent: 40, Done: 4, Bytes: 400}}
	paused.pause()
	if paused.dto.State != "paused" || paused.dto.Percent != 40 || paused.dto.Done != 4 || paused.dto.Bytes != 400 {
		t.Fatalf("paused task lost progress: %#v", paused.dto)
	}
	partial := &backgroundTask{dto: TaskDTO{State: "running", StartedAt: 1000, Percent: 100, Done: 10, Bytes: 1000}}
	partial.partial(errors.New("2 条媒体未匹配"))
	if partial.dto.State != "partial" || partial.dto.Percent != 100 || partial.dto.Error == "" {
		t.Fatalf("partial task state = %#v", partial.dto)
	}
}

func TestUpdatePlanTaskOutcomeHandlesPartial(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTask("sync-plan", "每日同步 · 测试群", "测试群")
	task.mu.Lock()
	task.dto.PlanID = "plan-1"
	task.dto.PlanRunID = "run-1"
	task.mu.Unlock()
	id := task.snapshot().ID

	f.UpdatePlanTaskOutcome("plan-1", "run-1", id, "partial", 3, 3, time.Time{}, "仍有 1 个媒体待补齐（Telegram 限流）")
	got := task.snapshot()
	if got.State != "partial" || got.RetryCount != 3 || got.MaxRetries != 3 {
		t.Fatalf("expected partial outcome on task, got %+v", got)
	}
	if got.Error == "" {
		t.Fatalf("expected partial message preserved on task error field, got %+v", got)
	}
}

func TestMergePlannedMediaPlanPreservesCompletedHistory(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{State: "running", PlanKnown: true}}
	task.completed = []TaskProgress{
		{ID: "1", Kind: "video", Done: true, Transferred: 1000, Expected: 1000},
		{ID: "2", Kind: "image", Done: true, Transferred: 200, Expected: 200},
	}
	remPlan := downloadPlan{
		IDs:        map[string]int64{"3": 500},
		Kinds:      map[string]string{"3": "video"},
		Total:      1,
		KnownBytes: 500,
		Videos:     1,
	}
	prevDone, prevBytes, planTotal, planBytes := task.mergePlannedMediaPlan(remPlan, [4]int{0, 1, 0, 0})
	if prevDone != 2 || prevBytes != 1200 {
		t.Fatalf("expected prevDone=2 prevBytes=1200, got %d %d", prevDone, prevBytes)
	}
	if planTotal != 3 || planBytes != 1700 {
		t.Fatalf("expected planTotal=3 planBytes=1700, got %d %d", planTotal, planBytes)
	}
	got := task.snapshot()
	if got.Images != 1 || got.Videos != 2 {
		t.Fatalf("expected images=1 videos=2, got %d %d", got.Images, got.Videos)
	}
	if got.PlanMediaBytes["image"] != 200 || got.PlanMediaBytes["video"] != 1500 {
		t.Fatalf("expected preserved per-type bytes image=200 video=1500, got %+v", got.PlanMediaBytes)
	}
}

func TestPauseCancelsAndUpdatesDetailImmediately(t *testing.T) {
	f := &Facade{}
	ctx, cancel := context.WithCancel(context.Background())
	task := &backgroundTask{dto: TaskDTO{ID: "task-pause", State: "running", Detail: "正在下载"}}
	f.op = &desktopOp{id: "op", cancel: cancel, task: task}
	if !f.Pause() {
		t.Fatal("pause should accept a running operation")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("pause did not cancel the operation context")
	}
	if detail := task.snapshot().Detail; !strings.Contains(detail, "正在安全暂停") {
		t.Fatalf("detail = %q", detail)
	}
}

func TestStopCancelsTaskContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	task := &backgroundTask{ctx: ctx, cancel: cancel, dto: TaskDTO{State: "running"}}
	task.stop()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("stopping a task must cancel its context")
	}
	if task.snapshot().State != "stopped" {
		t.Fatalf("expected stopped state, got %s", task.snapshot().State)
	}
}

func TestSyncTaskDisplaysTaskIncrement(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTask("sync", "同步聊天：测试", "测试")
	task.setSlug("chat-test")
	task.setDownloadPlan(364, 17608790184, 197, 167, 0, 0)
	task.setDownloadBaseline(5986, 125025154363, 3866, 2110, 0, 10)
	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Done: 5986, Total: 6350,
		Bytes: 125025154363, TotalBytes: 142633944547,
	})

	got := f.Tasks()[0]
	if got.Done != 0 || got.Total != 364 || got.Images != 197 || got.Videos != 167 || got.Files != 0 {
		t.Fatalf("new task must start from zero: %#v", got)
	}
	if got.Bytes != 0 || got.TotalBytes != 17608790184 {
		t.Fatalf("new task size must be the preview increment: %#v", got)
	}
	if got.DoneImages+got.DoneVideos+got.DoneAudio+got.DoneFiles != 0 {
		t.Fatalf("done composition must be zero: %#v", got)
	}
	// Display must never touch the persisted engine counters.
	if raw := task.snapshot(); raw.Done != 5986 || raw.Total != 6350 {
		t.Fatalf("engine counters were mutated: %#v", raw)
	}

	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Done: 6000, Total: 6350,
		Bytes: 125025154363 + 800*1024*1024, TotalBytes: 142633944547,
	})
	got = f.Tasks()[0]
	if got.Done != 14 || got.Total != 364 {
		t.Fatalf("progress must grow on the task plan: %#v", got)
	}
	if got.DoneImages+got.DoneVideos+got.DoneAudio+got.DoneFiles != got.Done {
		t.Fatalf("composition header must match downloaded count: %#v", got)
	}

	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Done: 6350, Total: 6350,
		Bytes: 142633944547, TotalBytes: 142633944547,
	})
	got = f.Tasks()[0]
	if got.Done != 364 || got.Total != 364 || got.Percent != 100 {
		t.Fatalf("completed task must reach its plan: %#v", got)
	}
	if got.DoneImages != 197 || got.DoneVideos != 167 || got.DoneFiles != 0 {
		t.Fatalf("completed composition must equal the plan: %#v", got)
	}
}

func TestLegacySyncTaskShowsRemainingIncrement(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTask("sync", "同步聊天：旧任务", "旧任务")
	task.setSlug("chat-missing")
	task.mu.Lock()
	task.dto.Images, task.dto.Videos, task.dto.Audio, task.dto.Files = 1661, 1123, 0, 4
	task.dto.PlanKnown = true
	task.mu.Unlock()
	task.updateDownload(DownloadSnapshot{
		State: "已暂停", Done: 5986, Total: 6350,
		Bytes: 125025154363, TotalBytes: 142633944547,
	})
	task.pause()

	got := f.Tasks()[0]
	if got.Done != 0 || got.Total != 364 {
		t.Fatalf("legacy paused task must show remaining work: %#v", got)
	}
	if got.TotalBytes != 17608641997 && got.TotalBytes != 17608790184 {
		t.Fatalf("legacy paused task size must be the remainder: %#v", got)
	}
	sum := got.DoneImages + got.DoneVideos + got.DoneAudio + got.DoneFiles
	if sum != 0 || got.Images+got.Videos+got.Audio+got.Files != 364 {
		t.Fatalf("legacy composition must use the remaining total: %#v", got)
	}
}

func TestAllocateCompositionSumsToTarget(t *testing.T) {
	plan := [4]int{4025, 2318, 0, 7}
	for _, target := range []int{0, 1, 364, 2788, 6350} {
		got := allocateComposition(plan, target)
		sum := got[0] + got[1] + got[2] + got[3]
		want := target
		if want > 6350 {
			want = 6350
		}
		if sum != want {
			t.Fatalf("target %d: sum=%d %v", target, sum, got)
		}
		for i := 0; i < 4; i++ {
			if got[i] > plan[i] {
				t.Fatalf("target %d: category %d overflow %v", target, i, got)
			}
		}
	}
}

func TestTaskPercentUsesDownloadedBytes(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	task := f.createTask("sync", "同步聊天：测试", "测试")
	task.setSlug("chat-test")
	task.setDownloadPlan(10, 1000, 10, 0, 0, 0)
	task.updateDownload(DownloadSnapshot{
		State: "正在下载", Done: 9, Total: 10,
		Bytes: 250, TotalBytes: 1000,
	})
	got := f.Tasks()[0]
	if got.Percent != 25 {
		t.Fatalf("percent must follow bytes (250/1000 = 25%%), got %d", got.Percent)
	}
}

func TestTaskKeepsAudioFileAndEmptyPlanSnapshots(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	f.a.Settings.LibraryRoot = t.TempDir()
	slug := "chat-test"
	if err := os.MkdirAll(filepath.Dir(f.a.sourcePath(slug)), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.a.sourcePath(slug), []byte(`{"messages":[{"id":1,"media_type":"photo"},{"id":2,"media_type":"video_file"}]}`), 0644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                   string
		total, images, videos  int
		audio, files           int
		wantBytes, transferred int64
	}{
		{"audio", 2, 0, 0, 2, 0, 1000, 200},
		{"files", 3, 0, 0, 0, 3, 1200, 300},
		{"empty", 0, 0, 0, 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := &backgroundTask{dto: TaskDTO{Kind: "sync", Slug: slug, State: "running"}}
			task.setDownloadPlan(tc.total, tc.wantBytes, tc.images, tc.videos, tc.audio, tc.files)
			task.setDownloadBaseline(5, 500, 3, 2, 0, 0)
			task.updateDownload(DownloadSnapshot{Done: 5, Total: 20, Bytes: 500 + tc.transferred, TotalBytes: 9000})
			for _, detail := range []bool{false, true} {
				got := task.snapshot()
				f.displayTask(&got, detail)
				if got.Total != tc.total || got.TotalBytes != tc.wantBytes || got.Bytes != tc.transferred ||
					got.Images != tc.images || got.Videos != tc.videos || got.Audio != tc.audio || got.Files != tc.files {
					t.Fatalf("source fallback or engine overwrote plan: %#v", got)
				}
			}
		})
	}
}

func TestTaskKeepsUnknownPlanSizeSnapshot(t *testing.T) {
	f := &Facade{}
	task := &backgroundTask{dto: TaskDTO{Kind: "sync", State: "running"}}
	task.setDownloadPlan(2, 0, 0, 0, 2, 0)
	task.updateDownload(DownloadSnapshot{Done: 1, Total: 10, Bytes: 100, TotalBytes: 5000})
	got := task.snapshot()
	f.displayTask(&got, false)
	if got.TotalBytes != 0 || got.Bytes != 100 || got.Percent != 50 {
		t.Fatalf("unknown snapshot size must remain unknown: %#v", got)
	}
}

func TestConcurrentTaskSavesKeepLatestRawSnapshot(t *testing.T) {
	f := &Facade{a: &App{ConfigDir: t.TempDir()}}
	const count = 24
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task := f.createTask("sync", "test", "")
			task.setDownloadPlan(2, 100, 0, 0, 2, 0)
			task.setDownloadBaseline(4, 400, 0, 0, 4, 0)
			task.updateDownload(DownloadSnapshot{Done: 4, Total: 6, Bytes: 400, TotalBytes: 500})
			f.saveTasks()
		}()
	}
	wg.Wait()
	b, err := os.ReadFile(f.taskStorePath())
	if err != nil {
		t.Fatal(err)
	}
	var stored []TaskDetailDTO
	if err := json.Unmarshal(b, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) != count {
		t.Fatalf("stored %d tasks, want %d", len(stored), count)
	}
	for _, task := range stored {
		if !task.PlanKnown || task.PlanTotal != 2 || task.Done != 4 || task.Bytes != 400 {
			t.Fatalf("stored data is stale or display-derived: %#v", task.TaskDTO)
		}
	}
}

func TestQuickFileLeavesActiveListBeforeNextTick(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{State: "running"}}
	r := &eventReporter{emit: func(_ string, data any) { task.updateDownload(data.(DownloadSnapshot)) }}
	r.Render(DownloadSnapshot{State: "正在下载", Active: []TaskProgress{{ID: "7", Name: "photo.jpg"}}})
	r.Render(DownloadSnapshot{State: "正在下载", Done: 1, Completed: []TaskProgress{{ID: "7", Name: "photo.jpg", Percent: 100, Done: true, Speed: 5000000, ElapsedMs: 42}}})
	got := task.detail()
	if len(got.Active) != 0 || len(got.Completed) != 1 || got.Completed[0].Speed != 5000000 {
		t.Fatalf("stale active or missing completion: %+v", got)
	}
}

func TestCompletedRecordsSurviveSamePassAndEmptyFrames(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{State: "running"}}
	task.updateDownload(DownloadSnapshot{Pass: 1, Completed: []TaskProgress{{ID: "1", Name: "one", Done: true}}})
	task.updateDownload(DownloadSnapshot{Pass: 1, Completed: []TaskProgress{{ID: "2", Name: "two", Done: true}}})
	task.updateDownload(DownloadSnapshot{Pass: 1})
	got := task.detail().Completed
	if len(got) != 2 || got[0].ID != "2" || got[1].ID != "1" {
		t.Fatalf("same-pass retry lost completed records: %#v", got)
	}
}

func TestReusablePlanTaskTracksRetriesUntilExhausted(t *testing.T) {
	f := &Facade{}
	task := f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: "plan-1", PlanRunID: "run-1", Title: "定时计划 · 聊天A", Chat: "聊天A"})
	id := task.snapshot().ID

	// Attempt 1 fails with retryable error -> task stays in retrying state (NOT failed).
	nextRetry := time.Now().Add(time.Minute)
	f.UpdatePlanTaskOutcome("plan-1", "run-1", id, "retrying", 1, 3, nextRetry, "网络连接暂时不可用")
	snap := task.snapshot()
	if snap.State != "retrying" || snap.RetryCount != 1 || snap.MaxRetries != 3 || snap.FinishedAt != 0 {
		t.Fatalf("expected retrying task with retryCount=1/3, got %+v", snap)
	}
	if f.hasRunningTasks() {
		t.Fatal("retrying task waiting between attempts must not block hasRunningTasks")
	}

	// Next retry reuses the exact same task record instead of creating a new one.
	reused := f.reusablePlanTask(id, "plan-1", "run-1")
	if reused != task {
		t.Fatalf("expected reusablePlanTask to return the existing task, got %v", reused)
	}
	if !reused.resume() {
		t.Fatal("expected retrying task to resume cleanly")
	}
	f.UpdatePlanTaskOutcome("plan-1", "run-1", id, "running", 1, 3, time.Time{}, "")
	if snap = task.snapshot(); snap.State != "running" || snap.RetryCount != 1 {
		t.Fatalf("unexpected resumed task snapshot: %+v", snap)
	}

	// Once all 3 retries are exhausted, task transitions to final failed state.
	f.UpdatePlanTaskOutcome("plan-1", "run-1", id, "failed", 3, 3, time.Time{}, "网络连接暂时不可用（已重试 3 次）")
	if snap = task.snapshot(); snap.State != "failed" || snap.RetryCount != 3 || snap.MaxRetries != 3 || snap.FinishedAt == 0 {
		t.Fatalf("expected final failed task with retryCount=3/3, got %+v", snap)
	}
	if len(f.Tasks()) != 1 {
		t.Fatalf("expected 1 single logical task record across all retries, got %d", len(f.Tasks()))
	}
}

func TestPreparationProgressUsesCountsAndKeepsLegacyPercent(t *testing.T) {
	task := &backgroundTask{dto: TaskDTO{Kind: "sync-plan", State: "running"}}
	task.setPhase("preparing", 0, "连接")
	for _, done := range []int{100, 1000, 20000} {
		task.reportPreparation(PreparationProgress{Start: 5, End: 44, Done: done, Unit: "条消息"})
		if got := task.snapshot(); got.PreparePercent != 5 || got.PrepareCurrent != done || got.PrepareTotal != 0 {
			t.Fatalf("invented progress with unknown total: %+v", got)
		}
	}
	task.reportPreparation(PreparationProgress{Start: 68, End: 89, Done: 1192, Total: 2384, Unit: "条消息"})
	got := task.snapshot()
	if got.PreparePermille != 785 || got.PreparePercent != 78 || got.PrepareTotal != 2384 {
		t.Fatalf("incorrect weighted progress: %+v", got)
	}
	encoded, err := json.Marshal(got)
	var legacy struct {
		Percent int `json:"preparePercent"`
	}
	if err != nil || json.Unmarshal(encoded, &legacy) != nil || legacy.Percent != 78 {
		t.Fatalf("incompatible task history: %s", encoded)
	}
	task.setPhase("downloading", 100, "下载")
	task.reportPreparation(PreparationProgress{Start: 68, End: 89, Done: 2384, Total: 2384})
	if got := task.snapshot(); got.PreparePercent != 100 || got.PrepareTotal != 0 || got.Detail != "下载" {
		t.Fatalf("late scan overwrote download: %+v", got)
	}
}

func TestLongHistoryPreservesSamplesAndPauseBoundaries(t *testing.T) {
	const start int64 = 1_700_000_000_000
	const size = 108000 // 60 hours
	task := &backgroundTask{}
	for i := 0; i < size; i++ {
		point := SpeedPoint{At: start + int64(i)*2000, Now: 100}
		if i == 10 {
			point.Now = 10000
		}
		if i == 500 {
			point.Now, point.Phase = 0, "paused"
		}
		task.appendSeriesPointLocked(point)
	}
	var n int
	var sum, peak float64
	var pause bool
	for i, point := range task.series {
		weight := max(1, point.Count)
		n += weight
		sum += float64(weight) * point.Now
		peak = max(peak, point.Now, point.Peak)
		if point.Phase == "paused" {
			pause = point.At == start+500*2000 && i+1 < len(task.series) && task.series[i+1].At == start+501*2000
		}
	}
	if !pause || n != size || peak != 10000 || int(sum+0.5) != size*100+9800 || task.series[0].At != start || len(task.series) > 3600 {
		t.Fatalf("count=%d peak=%v sum=%v pause=%v points=%d", n, peak, sum, pause, len(task.series))
	}
}

func TestAppendSeriesPointLockedPreservesFullLifecycle(t *testing.T) {
	task := &backgroundTask{}
	startAt := int64(1_700_000_000_000)
	// Simulate 5 hours of 2-second sampling (9000 points > 3600 cap).
	for i := 0; i < 9000; i++ {
		phase := ""
		if i < 15 {
			phase = "preparing"
		}
		task.appendSeriesPointLocked(SpeedPoint{
			At:    startAt + int64(i)*2000,
			Now:   float64((i % 50) * 100_000),
			Avg:   1_500_000,
			Phase: phase,
		})
	}
	if len(task.series) > 3600 {
		t.Fatalf("expected bounded series <= 3600 points, got %d", len(task.series))
	}
	first := task.series[0]
	last := task.series[len(task.series)-1]
	// Opening timestamp must stay near task start (not truncated to last 2 hours).
	if first.At-startAt > 120_000 {
		t.Fatalf("full lifecycle start lost: first.At=%d vs startAt=%d", first.At, startAt)
	}
	expectedEnd := startAt + 8999*2000
	if last.At != expectedEnd {
		t.Fatalf("latest high-res sample mismatch: got %d want %d", last.At, expectedEnd)
	}
}
