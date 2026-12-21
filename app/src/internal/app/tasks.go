package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"telegramarchivekit/internal/archive"
	"telegramarchivekit/internal/platform"
)

// ErrBatchPartial marks a finished batch with some chats that still have
// missing media. The task is kept as partial instead of a hard failure.
var ErrBatchPartial = errors.New("批量更新部分完成")

// TaskBatchItemDTO is one chat in a multi-chat task.
type TaskBatchItemDTO struct {
	Name       string  `json:"name"`
	ChatID     string  `json:"chatId,omitempty"`
	ChatType   string  `json:"chatType,omitempty"`
	OnlineName string  `json:"onlineName,omitempty"`
	Slug       string  `json:"slug,omitempty"`
	Peer       string  `json:"peer,omitempty"`
	TaskID     string  `json:"taskId,omitempty"`
	Messages   int     `json:"messages,omitempty"`
	Media      int     `json:"media,omitempty"`
	Images     int     `json:"images,omitempty"`
	Videos     int     `json:"videos,omitempty"`
	Audio      int     `json:"audio,omitempty"`
	Files      int     `json:"files,omitempty"`
	Bytes      int64   `json:"bytes,omitempty"`
	Status     string  `json:"status,omitempty"`
	State      string  `json:"state,omitempty"`
	Detail     string  `json:"detail,omitempty"`
	Error      string  `json:"error,omitempty"`
	Percent    int     `json:"percent,omitempty"`
	Downloaded int64   `json:"downloadedBytes,omitempty"`
	TotalBytes int64   `json:"totalBytes,omitempty"`
	Speed      float64 `json:"speed,omitempty"`
	DoneMedia  int     `json:"doneMedia,omitempty"`
	TotalMedia int     `json:"totalMedia,omitempty"`
}

// BatchItemUpdate is a partial live update for one batch row. Status, TaskID
// and Error are only written when non-empty; progress fields are written only
// when Progress is set, so a status-only update cannot erase a running bar.
type BatchItemUpdate struct {
	Status     string
	ChatID     string
	ChatType   string
	Slug       string
	TaskID     string
	State      string
	Detail     string
	Error      string
	ResetError bool
	Progress   bool
	Percent    int
	Downloaded int64
	TotalBytes int64
	Speed      float64
	DoneMedia  int
	TotalMedia int
}

// TaskDTO is one background operation shown in the desktop task center.
type TaskDTO struct {
	ID                  string             `json:"id"`
	Kind                string             `json:"kind"`
	PlanID              string             `json:"planId,omitempty"`
	PlanRunID           string             `json:"planRunId,omitempty"`
	WebWarning          string             `json:"webWarning,omitempty"`
	LibraryKey          string             `json:"libraryKey,omitempty"`
	Title               string             `json:"title"`
	Chat                string             `json:"chat,omitempty"`
	ChatID              string             `json:"chatId,omitempty"`
	ChatType            string             `json:"chatType,omitempty"`
	Slug                string             `json:"slug,omitempty"`
	Mode                string             `json:"mode,omitempty"`
	Source              string             `json:"source,omitempty"`
	Target              string             `json:"target,omitempty"`
	Messages            int                `json:"messages,omitempty"`
	Media               int                `json:"media,omitempty"`
	Images              int                `json:"images,omitempty"`
	Videos              int                `json:"videos,omitempty"`
	Audio               int                `json:"audio,omitempty"`
	Files               int                `json:"files,omitempty"`
	DoneImages          int                `json:"doneImages,omitempty"`
	DoneVideos          int                `json:"doneVideos,omitempty"`
	DoneAudio           int                `json:"doneAudio,omitempty"`
	DoneFiles           int                `json:"doneFiles,omitempty"`
	DoneStats           bool               `json:"doneStats,omitempty"`
	PlanKnown           bool               `json:"planKnown,omitempty"`
	PlanTotal           int                `json:"planTotal,omitempty"`
	PlanBytes           int64              `json:"planBytes,omitempty"`
	PlanMediaBytes      map[string]int64   `json:"planMediaBytes,omitempty"`
	BaselineTotal       int                `json:"baselineTotal,omitempty"`
	BaselineBytes       int64              `json:"baselineBytes,omitempty"`
	BaselineImages      int                `json:"baselineImages,omitempty"`
	BaselineVideos      int                `json:"baselineVideos,omitempty"`
	BaselineAudio       int                `json:"baselineAudio,omitempty"`
	BaselineFiles       int                `json:"baselineFiles,omitempty"`
	FilesDone           int                `json:"filesDone,omitempty"`
	FilesTotal          int                `json:"filesTotal,omitempty"`
	Detail              string             `json:"detail,omitempty"`
	State               string             `json:"state"`           // running|done|failed
	Phase               string             `json:"phase,omitempty"` // preparing|downloading|reconnecting|retrying|building
	PreparePercent      int                `json:"preparePercent,omitempty"`
	PreparePermille     int                `json:"preparePermille,omitempty"`
	PrepareCurrent      int                `json:"prepareCurrent,omitempty"`
	PrepareTotal        int                `json:"prepareTotal,omitempty"`
	PrepareUnit         string             `json:"prepareUnit,omitempty"`
	Percent             int                `json:"percent"`
	AvgSpeed            float64            `json:"avgSpeed,omitempty"`
	SpeedNow            float64            `json:"speedNow,omitempty"`
	PeakSpeed           float64            `json:"peakSpeed,omitempty"`
	Bytes               int64              `json:"bytes,omitempty"`
	TotalBytes          int64              `json:"totalBytes,omitempty"`
	TotalBytesEstimated bool               `json:"totalBytesEstimated,omitempty"`
	Done                int                `json:"done,omitempty"`
	Total               int                `json:"total,omitempty"`
	ETAMs               int64              `json:"etaMs,omitempty"`
	ElapsedMs           int64              `json:"elapsedMs,omitempty"`
	Concurrent          int                `json:"concurrent,omitempty"`
	Threads             int                `json:"threads,omitempty"`
	StallTimeoutSeconds int                `json:"stallTimeoutSeconds,omitempty"`
	TransferAdjustment  string             `json:"transferAdjustment,omitempty"`
	StartedAt           int64              `json:"startedAt"`
	FinishedAt          int64              `json:"finishedAt,omitempty"`
	Error               string             `json:"error,omitempty"`
	RetryCount          int                `json:"retryCount,omitempty"`
	MaxRetries          int                `json:"maxRetries,omitempty"`
	NextRetryAt         int64              `json:"nextRetryAt,omitempty"`
	RecordsComplete     bool               `json:"recordsComplete,omitempty"`
	Batch               []TaskBatchItemDTO `json:"batch,omitempty"`
}

// SpeedPoint is one persisted sample of a download task's speed curve.
type SpeedPoint struct {
	At    int64   `json:"at"`
	Now   float64 `json:"now"`
	Avg   float64 `json:"avg"`
	Phase string  `json:"phase,omitempty"`
	Peak  float64 `json:"peak,omitempty"`
	Count int     `json:"count,omitempty"`
	EndAt int64   `json:"endAt,omitempty"`
}

// TaskDetailDTO adds the full speed series; it is only fetched on demand so
// the 600ms state poll stays small.
type TaskDetailDTO struct {
	TaskDTO
	Series    []SpeedPoint   `json:"series,omitempty"`
	Active    []TaskProgress `json:"active,omitempty"`
	Completed []TaskProgress `json:"completed,omitempty"`
}

type backgroundTask struct {
	mu           sync.Mutex
	dto          TaskDTO
	series       []SpeedPoint
	active       []TaskProgress
	completed    []TaskProgress
	lastPass     int
	lastSampleAt time.Time
	activeBaseMs int64
	activeSince  time.Time
	ctx          context.Context
	cancel       context.CancelFunc
	workerDone   chan struct{}
}

// context returns the cancellation context owned by this task. Persisted tasks
// loaded from disk are not running, so they fall back to a background context.
func (t *backgroundTask) context() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx == nil {
		return context.Background()
	}
	return t.ctx
}

func (t *backgroundTask) setChat(chat string) {
	t.mu.Lock()
	t.dto.Chat = chat
	t.mu.Unlock()
}

func (t *backgroundTask) setTitle(title string) {
	t.mu.Lock()
	if title != "" {
		t.dto.Title = title
	}
	t.mu.Unlock()
}

func (t *backgroundTask) setSlug(slug string) {
	t.mu.Lock()
	t.dto.Slug = slug
	t.mu.Unlock()
}

// Publish the workspace and its Telegram identity as one snapshot. A
// directory can be renamed, while different peer types can share an ID.
func (t *backgroundTask) setWorkspace(slug string, chat Chat) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dto.Slug, t.dto.ChatID, t.dto.ChatType = slug, chat.ID, chat.Type
}

// setInfo fills the type-specific detail fields. Only non-zero values replace
// existing data so callers can update one aspect at a time.
func (t *backgroundTask) setInfo(chatID, mode, source, target string, messages, media int) {
	t.mu.Lock()
	if chatID != "" {
		t.dto.ChatID = chatID
	}
	if mode != "" {
		t.dto.Mode = mode
	}
	if source != "" {
		t.dto.Source = source
	}
	if target != "" {
		t.dto.Target = target
	}
	if messages > 0 {
		t.dto.Messages = messages
	}
	if media > 0 {
		t.dto.Media = media
	}
	t.mu.Unlock()
}

func (t *backgroundTask) setStats(messages, media int) {
	t.mu.Lock()
	if messages > 0 {
		t.dto.Messages = messages
	}
	if media > 0 {
		t.dto.Media = media
	}
	t.mu.Unlock()
}

func (t *backgroundTask) setBatch(items []TaskBatchItemDTO) {
	t.mu.Lock()
	t.dto.Batch = append([]TaskBatchItemDTO(nil), items...)
	t.mu.Unlock()
}

func (t *backgroundTask) setBatchItemStatus(index int, status string) {
	t.mu.Lock()
	if index >= 0 && index < len(t.dto.Batch) {
		t.dto.Batch[index].Status = status
	}
	t.mu.Unlock()
}

func (t *backgroundTask) updateBatchItem(index int, u BatchItemUpdate) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if index < 0 || index >= len(t.dto.Batch) {
		return
	}
	item := &t.dto.Batch[index]
	if u.ChatID != "" {
		item.ChatID = u.ChatID
	}
	if u.ChatType != "" {
		item.ChatType = u.ChatType
	}
	if u.Slug != "" {
		item.Slug = u.Slug
	}
	if u.Status != "" {
		item.Status = u.Status
	}
	if u.TaskID != "" {
		item.TaskID = u.TaskID
	}
	if u.State != "" {
		item.State = u.State
	}
	if u.Detail != "" {
		item.Detail = u.Detail
	}
	if u.ResetError {
		item.Error = ""
	} else if u.Error != "" {
		item.Error = u.Error
	}
	if u.Progress {
		percent := u.Percent
		if percent < 0 {
			percent = 0
		}
		if percent > 100 {
			percent = 100
		}
		item.Percent = percent
		if u.Downloaded > 0 {
			item.Downloaded = u.Downloaded
		}
		if u.TotalBytes > 0 {
			item.TotalBytes = u.TotalBytes
		}
		item.Speed = max(0, u.Speed)
		if u.TotalMedia > 0 {
			item.DoneMedia = u.DoneMedia
			item.TotalMedia = u.TotalMedia
		}
	}
}

func (t *backgroundTask) setMediaStats(images, videos, audio, files int) {
	t.mu.Lock()
	if images > 0 {
		t.dto.Images = images
	}
	if videos > 0 {
		t.dto.Videos = videos
	}
	if audio > 0 {
		t.dto.Audio = audio
	}
	if files > 0 {
		t.dto.Files = files
	}
	t.mu.Unlock()
}

// Capture settings at start/resume. History must not inherit later changes
// from the settings page. The engine can still report adjusted concurrency.
func (t *backgroundTask) setTransferConfig(s Settings) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dto.Concurrent, t.dto.Threads = s.Concurrent, s.Threads
	t.dto.StallTimeoutSeconds, t.dto.TransferAdjustment = s.StallTimeoutSeconds, s.TransferAdjustment
}

func (t *backgroundTask) setTotalBytes(total int64) {
	t.mu.Lock()
	if total > 0 {
		t.dto.TotalBytes = total
	}
	t.mu.Unlock()
}

// setDownloadPlan stores the increment this task will download, exactly as the
// preview dialog shows it. The engine's raw progress still counts the whole
// chat, so this plan is the only authoritative task denominator.
func (t *backgroundTask) setDownloadPlan(total int, bytes int64, images, videos, audio, files int) {
	t.setMediaPlan(downloadPlan{Total: total, KnownBytes: bytes}, [4]int{images, videos, audio, files})
}

func (t *backgroundTask) setMediaPlan(plan downloadPlan, counts [4]int) {
	// Sum the final size of each message only once. A partially sized group
	// has no reliable denominator, even if other groups are fully known.
	sizes := make(map[string]int64, 4)
	known := make(map[string]int, 4)
	for id, size := range plan.IDs {
		if size > 0 {
			kind := plan.Kinds[id]
			sizes[kind] += size
			known[kind]++
		}
	}
	for i, kind := range []string{"image", "video", "audio", "file"} {
		if known[kind] != counts[i] {
			delete(sizes, kind)
		}
	}
	t.mu.Lock()
	t.dto.Images, t.dto.Videos, t.dto.Audio, t.dto.Files = counts[0], counts[1], counts[2], counts[3]
	t.dto.PlanTotal = plan.Total
	t.dto.PlanBytes = plan.KnownBytes
	t.dto.PlanMediaBytes = sizes
	t.dto.PlanKnown = true
	t.mu.Unlock()
}

// mergePlannedMediaPlan preserves completed history from earlier retry attempts
// on the same logical task so totalBytes, total count, and per-type sizes stay
// consistent instead of shrinking to only the last retry's remaining files.
func (t *backgroundTask) mergePlannedMediaPlan(plan downloadPlan, counts [4]int) (prevDone int, prevBytes int64, planTotal int, planBytes int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.dto.PlanKnown || len(t.completed) == 0 {
		sizes := make(map[string]int64, 4)
		known := make(map[string]int, 4)
		for id, size := range plan.IDs {
			if size > 0 {
				kind := plan.Kinds[id]
				sizes[kind] += size
				known[kind]++
			}
		}
		for i, kind := range []string{"image", "video", "audio", "file"} {
			if known[kind] != counts[i] {
				delete(sizes, kind)
			}
		}
		t.dto.Images, t.dto.Videos, t.dto.Audio, t.dto.Files = counts[0], counts[1], counts[2], counts[3]
		t.dto.PlanTotal = plan.Total
		t.dto.PlanBytes = plan.KnownBytes
		t.dto.PlanMediaBytes = sizes
		t.dto.PlanKnown = true
		return 0, 0, plan.Total, plan.KnownBytes
	}

	kindIndex := func(raw string) (int, string) {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "image", "photo", "sticker", "图片":
			return 0, "image"
		case "video", "video_file", "video_message", "animation", "视频":
			return 1, "video"
		case "audio", "voice", "audio_file", "voice_message", "音频", "语音":
			return 2, "audio"
		default:
			return 3, "file"
		}
	}

	var prevCounts [4]int
	var prevKindBytes [4]int64
	seen := make(map[string]bool, len(t.completed))
	for _, rec := range t.completed {
		if !rec.Done || rec.ID == "" || seen[rec.ID] {
			continue
		}
		if _, pending := plan.IDs[rec.ID]; pending {
			continue
		}
		seen[rec.ID] = true
		idx, _ := kindIndex(rec.Kind)
		sz := rec.Transferred
		if sz <= 0 {
			sz = max(0, rec.Expected)
		}
		prevDone++
		prevBytes += sz
		prevCounts[idx]++
		prevKindBytes[idx] += sz
	}

	remKindBytes := make(map[string]int64, 4)
	remKindKnown := make(map[string]int, 4)
	for id, size := range plan.IDs {
		if size > 0 {
			k := plan.Kinds[id]
			remKindBytes[k] += size
			remKindKnown[k]++
		}
	}
	sizes := make(map[string]int64, 4)
	for i, kind := range []string{"image", "video", "audio", "file"} {
		totalKind := prevCounts[i] + counts[i]
		if totalKind == 0 {
			continue
		}
		if remKindKnown[kind] == counts[i] {
			sizes[kind] = prevKindBytes[i] + remKindBytes[kind]
		}
	}

	planTotal = prevDone + plan.Total
	planBytes = prevBytes + plan.KnownBytes
	t.dto.Images = prevCounts[0] + counts[0]
	t.dto.Videos = prevCounts[1] + counts[1]
	t.dto.Audio = prevCounts[2] + counts[2]
	t.dto.Files = prevCounts[3] + counts[3]
	t.dto.PlanTotal = planTotal
	t.dto.PlanBytes = planBytes
	t.dto.PlanMediaBytes = sizes
	t.dto.PlanKnown = true
	return prevDone, prevBytes, planTotal, planBytes
}

func (t *backgroundTask) setDownloadBaseline(total int, bytes int64, images, videos, audio, files int) {
	t.mu.Lock()
	t.dto.BaselineTotal = total
	t.dto.BaselineBytes = bytes
	t.dto.BaselineImages = images
	t.dto.BaselineVideos = videos
	t.dto.BaselineAudio = audio
	t.dto.BaselineFiles = files
	t.mu.Unlock()
}

// copyStats advances byte/file counters for copy-style tasks without
// clobbering the generic download fields used by sync tasks.
func (t *backgroundTask) copyStats(doneBytes, totalBytes int64, filesDone, filesTotal, percent int, detail string) {
	t.mu.Lock()
	if totalBytes > 0 {
		t.dto.TotalBytes = totalBytes
	}
	t.dto.Bytes = doneBytes
	if filesTotal > 0 {
		t.dto.FilesDone = filesDone
		t.dto.FilesTotal = filesTotal
	}
	if percent >= 0 {
		if percent > 100 {
			percent = 100
		}
		t.dto.Percent = percent
	}
	if detail != "" {
		t.dto.Detail = detail
	}
	t.mu.Unlock()
}

func (t *backgroundTask) fileProgress(done, total int) {
	t.mu.Lock()
	if total > 0 {
		t.dto.FilesDone = done
		t.dto.FilesTotal = total
	}
	t.mu.Unlock()
}

// PreparationProgress describes real work in one part of the preparation
// pipeline. A missing denominator never advances the estimate on a timer.
type PreparationProgress struct {
	Stage, Unit string
	Start, End  int
	Done, Total int
}

func (t *backgroundTask) reportPreparation(p PreparationProgress) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dto.State != "running" || t.dto.Phase != "preparing" {
		return
	}
	value := p.Start * 10
	if p.Total > 0 && p.End > p.Start {
		value += (p.End - p.Start) * 10 * min(max(0, p.Done), p.Total) / p.Total
	}
	// Keep the legacy integer field readable by previous desktop versions.
	t.dto.PreparePermille = max(t.dto.PreparePermille, t.dto.PreparePercent*10, min(999, value))
	t.dto.PreparePercent = t.dto.PreparePermille / 10
	t.dto.PrepareCurrent, t.dto.PrepareTotal, t.dto.PrepareUnit = p.Done, p.Total, p.Unit
	t.dto.Detail = p.Stage
}

func (t *backgroundTask) setPhase(phase string, preparePercent int, detail string) {
	t.mu.Lock()
	t.dto.PrepareCurrent, t.dto.PrepareTotal, t.dto.PrepareUnit = 0, 0, ""
	if phase == "building" {
		t.dto.SpeedNow, t.dto.ETAMs = 0, 0
		t.active = nil
	}
	if phase != "" {
		t.dto.Phase = phase
	}
	if preparePercent >= 0 {
		if preparePercent > 100 {
			preparePercent = 100
		}
		if preparePercent > t.dto.PreparePercent || phase == "preparing" {
			t.dto.PreparePercent = preparePercent
			t.dto.PreparePermille = preparePercent * 10
		}
	}
	if detail != "" {
		t.dto.Detail = detail
	}
	now := time.Now()
	if phase != "" && phase != "downloading" {
		if len(t.series) == 0 || t.series[len(t.series)-1].Phase != phase || now.Sub(t.lastSampleAt) >= 2000*time.Millisecond {
			t.lastSampleAt = now
			t.appendSeriesPointLocked(SpeedPoint{At: now.UnixMilli(), Now: 0, Avg: t.dto.AvgSpeed, Phase: phase})
		}
	}
	t.mu.Unlock()
}

// Keep recent samples intact and compact older history by elapsed time.
// Repeatedly halving every old sample would erase the start of long runs.
func (t *backgroundTask) appendSeriesPointLocked(pt SpeedPoint) {
	const maxPoints, recent = 3600, 900
	t.series = append(t.series, pt)
	if len(t.series) <= maxPoints {
		return
	}
	head := t.series[:len(t.series)-recent]
	start := head[0].At
	// Align successive compactions so older buckets never straddle new boundaries.
	width := int64(1)
	for (head[len(head)-1].At-start)/width >= 1800 {
		width *= 2
	}
	out := make([]SpeedPoint, 0, maxPoints)
	for i := 0; i < len(head); {
		p := head[i]
		end := start + ((p.At-start)/width+1)*width
		j := i + 1
		for j < len(head) && head[j].At < end && head[j].Phase == p.Phase {
			next := head[j]
			left, right := max(1, p.Count), max(1, next.Count)
			p.Peak = max(p.Peak, p.Now, next.Peak, next.Now)
			p.Now = (p.Now*float64(left) + next.Now*float64(right)) / float64(left+right)
			p.Count, p.EndAt = left+right, max(next.At, next.EndAt)
			p.Avg = next.Avg
			j++
		}
		out = append(out, p)
		i = j
	}
	// Even a pathological stream of alternating phases must stay bounded.
	if len(out) > maxPoints-recent {
		for i := 1; i < 1800; i++ {
			out[i] = out[i*(len(out)-1)/1799]
		}
		out = out[:1800]
	}
	t.series = append(out, t.series[len(head):]...)
}

func (t *backgroundTask) update(percent int, detail string) {
	t.mu.Lock()
	if percent >= 0 {
		if percent > 100 {
			percent = 100
		}
		t.dto.Percent = percent
	}
	if detail != "" {
		t.dto.Detail = detail
	}
	t.mu.Unlock()
}

// Sample every two seconds and at phase transitions.
func (t *backgroundTask) updateDownload(s DownloadSnapshot) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s.Percent >= 0 {
		t.dto.Percent = int(s.Percent + 0.5)
		if t.dto.Percent > 100 {
			t.dto.Percent = 100
		}
	}
	if s.State != "" {
		t.dto.Detail = s.State
		if s.Total > 0 {
			t.dto.Detail = fmt.Sprintf("%s · %d/%d 个媒体", s.State, s.Done, s.Total)
		}
	}
	pointPhase := ""
	stateText := strings.TrimSpace(s.State)
	switch {
	case strings.Contains(stateText, "重连") || strings.Contains(stateText, "重建连接") || strings.Contains(stateText, "代理"):
		t.dto.Phase = "reconnecting"
		pointPhase = "reconnecting"
	case strings.Contains(stateText, "重试") || strings.Contains(stateText, "限流"):
		t.dto.Phase = "retrying"
		pointPhase = "retrying"
	case stateText == "正在连接" || stateText == "准备下载":
		if !t.dto.PlanKnown {
			t.dto.Phase = "preparing"
			pointPhase = "preparing"
		} else {
			t.dto.Phase = "downloading"
			t.dto.PreparePercent = 100
		}
	default:
		t.dto.Phase = "downloading"
		t.dto.PreparePercent = 100
	}
	t.dto.AvgSpeed = s.SpeedAvg
	if t.dto.Phase != "preparing" {
		t.dto.PreparePermille = t.dto.PreparePercent * 10
		t.dto.PrepareCurrent, t.dto.PrepareTotal, t.dto.PrepareUnit = 0, 0, ""
	}
	t.dto.SpeedNow = s.SpeedNow
	if s.SpeedPeak > t.dto.PeakSpeed {
		t.dto.PeakSpeed = s.SpeedPeak
	}
	if s.SpeedNow > t.dto.PeakSpeed {
		t.dto.PeakSpeed = s.SpeedNow
	}
	t.dto.RecordsComplete = true
	t.dto.Bytes = s.Bytes
	t.dto.TotalBytes = s.TotalBytes
	t.dto.TotalBytesEstimated = s.TotalBytesEstimated
	t.dto.Done = s.Done
	t.dto.Total = s.Total
	t.dto.ETAMs = s.ETAMs
	if s.Concurrent > 0 {
		t.dto.Concurrent = s.Concurrent
	}
	if s.Threads > 0 {
		t.dto.Threads = s.Threads
	}
	// Keep preserved paused active rows visible across initial "正在连接 / 准备下载"
	// frames until live download workers publish fresh active rows (or finish).
	if len(s.Active) > 0 || s.State == "已完成" || s.State == "正在下载" || len(t.active) == 0 {
		t.active = append([]TaskProgress(nil), s.Active...)
	}
	// Each attempt has its own capture, including retries in the same pass.
	// Keep records from previous attempts when a later frame has fewer entries.
	t.completed = mergeTaskProgress(s.Completed, t.completed)
	if s.Pass > 0 {
		t.lastPass = s.Pass
	}
	if !t.activeSince.IsZero() {
		t.dto.ElapsedMs = t.activeBaseMs + time.Since(t.activeSince).Milliseconds()
	} else if t.dto.ElapsedMs <= 0 && s.ElapsedMs > 0 {
		t.dto.ElapsedMs = s.ElapsedMs
	}
	now := time.Now()
	// Sample every 2 seconds and retain full lifecycle via progressive older-history compaction.
	if len(t.series) == 0 || now.Sub(t.lastSampleAt) >= 2000*time.Millisecond || t.series[len(t.series)-1].Phase != pointPhase {
		t.lastSampleAt = now
		t.appendSeriesPointLocked(SpeedPoint{At: now.UnixMilli(), Now: s.SpeedNow, Avg: s.SpeedAvg, Phase: pointPhase})
	}
}

func (t *backgroundTask) currentElapsedLocked() int64 {
	if t.dto.State == "running" && !t.activeSince.IsZero() {
		return t.activeBaseMs + time.Since(t.activeSince).Milliseconds()
	}
	return t.dto.ElapsedMs
}

func (t *backgroundTask) snapshot() TaskDTO {
	t.mu.Lock()
	defer t.mu.Unlock()
	dto := copyTaskDTO(t.dto)
	dto.ElapsedMs = t.currentElapsedLocked()
	return dto
}

func (t *backgroundTask) detail() TaskDetailDTO {
	t.mu.Lock()
	defer t.mu.Unlock()
	dto := copyTaskDTO(t.dto)
	dto.ElapsedMs = t.currentElapsedLocked()
	return TaskDetailDTO{
		TaskDTO:   dto,
		Series:    append([]SpeedPoint{}, t.series...),
		Active:    append([]TaskProgress{}, t.active...),
		Completed: append([]TaskProgress{}, t.completed...),
	}
}

func copyTaskDTO(dto TaskDTO) TaskDTO {
	dto.PlanMediaBytes = maps.Clone(dto.PlanMediaBytes)
	if len(dto.Batch) > 0 {
		dto.Batch = append([]TaskBatchItemDTO(nil), dto.Batch...)
	}
	return dto
}

func (t *backgroundTask) finish(err error) {
	t.mu.Lock()
	if t.dto.State != "running" {
		t.mu.Unlock()
		return
	}
	t.closeRunning()
	if err != nil {
		t.dto.State = "failed"
		t.dto.Error = err.Error()
	} else {
		t.dto.State = "done"
		t.dto.Percent = 100
	}
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *backgroundTask) pause() {
	t.pauseWithOptions(false)
}

func (t *backgroundTask) pauseWithOptions(preserveActive bool) {
	t.mu.Lock()
	if t.dto.State != "running" {
		t.mu.Unlock()
		return
	}
	var frozen []TaskProgress
	if preserveActive && len(t.active) > 0 {
		frozen = make([]TaskProgress, len(t.active))
		for i, item := range t.active {
			item.Speed = 0
			item.ETAMs = 0
			item.Stalled = false
			frozen[i] = item
		}
	}
	t.closeRunning()
	if len(frozen) > 0 {
		t.active = frozen
	}
	t.dto.State = "paused"
	t.dto.Phase = "paused"
	t.dto.Detail = "任务已暂停，可继续下载"
	t.dto.Error = "任务已暂停，可继续下载"
	t.appendSeriesPointLocked(SpeedPoint{At: time.Now().UnixMilli(), Now: 0, Avg: t.dto.AvgSpeed, Phase: "paused"})
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *backgroundTask) stop() {
	t.mu.Lock()
	if t.dto.State != "running" && t.dto.State != "paused" && t.dto.State != "partial" && t.dto.State != "retrying" {
		t.mu.Unlock()
		return
	}
	t.closeRunning()
	t.dto.State = "stopped"
	t.dto.NextRetryAt = 0
	t.dto.Error = "任务已终止，进度已保留"
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *backgroundTask) setRetrying(retryCount, maxRetries int, nextRetryAt int64, detail string) {
	t.mu.Lock()
	if t.dto.State == "running" {
		t.closeRunning()
	}
	t.dto.State = "retrying"
	t.dto.Phase = "retrying"
	t.dto.RetryCount = retryCount
	t.dto.MaxRetries = maxRetries
	t.dto.NextRetryAt = nextRetryAt
	t.dto.FinishedAt = 0
	if detail != "" {
		t.dto.Detail = detail
		t.dto.Error = detail
	}
	t.appendSeriesPointLocked(SpeedPoint{At: time.Now().UnixMilli(), Now: 0, Avg: t.dto.AvgSpeed, Phase: "retrying"})
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *backgroundTask) setRetryAttempt(retryCount, maxRetries int) {
	t.mu.Lock()
	t.dto.RetryCount = retryCount
	t.dto.MaxRetries = maxRetries
	t.dto.NextRetryAt = 0
	if retryCount > 0 {
		if maxRetries > 0 {
			t.dto.Detail = fmt.Sprintf("正在进行第 %d/%d 次重试…", retryCount, maxRetries)
		} else {
			t.dto.Detail = fmt.Sprintf("正在进行第 %d 次重试…", retryCount)
		}
	}
	t.mu.Unlock()
}

func (t *backgroundTask) setFinalPlanOutcome(state, detail string, retryCount, maxRetries int) {
	t.mu.Lock()
	if t.dto.State == "running" {
		t.closeRunning()
	} else if t.dto.FinishedAt == 0 {
		t.dto.FinishedAt = time.Now().UnixMilli()
	}
	t.dto.State = state
	t.dto.NextRetryAt = 0
	if retryCount > 0 {
		t.dto.RetryCount = retryCount
	}
	if maxRetries > 0 {
		t.dto.MaxRetries = maxRetries
	}
	if detail != "" {
		t.dto.Detail = detail
		t.dto.Error = detail
	}
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (t *backgroundTask) partial(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dto.State != "running" {
		return
	}
	t.closeRunning()
	t.dto.State = "partial"
	if err != nil {
		t.dto.Error = err.Error()
	}
}

func (t *backgroundTask) closeRunning() {
	now := time.Now()
	if !t.activeSince.IsZero() {
		t.activeBaseMs += now.Sub(t.activeSince).Milliseconds()
		t.activeSince = time.Time{}
	} else if t.activeBaseMs <= 0 && t.dto.ElapsedMs > 0 {
		t.activeBaseMs = t.dto.ElapsedMs
	}
	t.dto.FinishedAt = now.UnixMilli()
	t.dto.ETAMs = 0
	t.dto.SpeedNow = 0
	t.active = nil
	t.dto.ElapsedMs = t.activeBaseMs
}

// resume reuses one logical task after a pause or a recoverable failure. The
// accumulated elapsed time contains active download time only.
func (t *backgroundTask) resume() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.dto.State {
	case "paused", "retrying", "failed", "partial":
	default:
		return false
	}
	if t.activeBaseMs <= 0 && t.dto.ElapsedMs > 0 {
		t.activeBaseMs = t.dto.ElapsedMs
	}
	t.dto.State = "running"
	t.dto.Error = ""
	t.dto.WebWarning = ""
	t.dto.FinishedAt = 0
	t.dto.NextRetryAt = 0
	t.dto.ETAMs = 0
	// Keep preserved paused active files (when chunk-resumable download is on) so
	// resuming smoothly continues displaying the exact paused rows until live
	// progress frames take over, instead of flashing empty.
	if t.activeSince.IsZero() {
		t.activeSince = time.Now()
	}
	return true
}

// mergeTaskProgress prepends records from a newer repair pass while keeping
// earlier completions, so the task detail can show the whole run. Both inputs
// use newest-first order.
func mergeTaskProgress(newer, older []TaskProgress) []TaskProgress {
	key := func(p TaskProgress) string {
		if p.ID != "" {
			return p.ID + "\x00" + p.Name
		}
		return p.Name
	}
	seen := make(map[string]bool, len(older))
	for _, p := range older {
		seen[key(p)] = true
	}
	out := make([]TaskProgress, 0, len(newer)+len(older))
	for _, p := range newer {
		k := key(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return append(out, older...)
}

// createTask registers a running task without starting a goroutine. One-click
// sync uses it so downloads show up in the same persisted history as imports
// and exports.
func (f *Facade) createTask(kind, title, chat string) *backgroundTask {
	return f.createTaskRecord(TaskDTO{Kind: kind, Title: title, Chat: chat})
}

func (f *Facade) createTaskRecord(dto TaskDTO) *backgroundTask {
	f.taskMu.Lock()
	if f.a != nil && f.a.Settings.LibraryRoot != "" {
		dto.LibraryKey = libraryFingerprint(f.a.Settings.LibraryRoot)
	}
	f.taskSeq++
	id := fmt.Sprintf("task-%d-%d", time.Now().UnixNano(), f.taskSeq)
	ctx, cancel := context.WithCancel(context.Background())
	dto.ID, dto.State, dto.StartedAt = id, "running", time.Now().UnixMilli()
	task := &backgroundTask{
		dto:         dto,
		activeSince: time.Now(),
		ctx:         ctx,
		cancel:      cancel,
	}
	f.tasks = append([]*backgroundTask{task}, f.tasks...)
	f.tasks = retainTaskRecords(f.tasks)
	f.taskMu.Unlock()
	f.saveTasks()
	return task
}

func retainTaskRecords(tasks []*backgroundTask) []*backgroundTask {
	regular := 0
	runs := make(map[string]map[string]bool)
	out := tasks[:0]
	for _, task := range tasks {
		dto := task.snapshot()
		if dto.PlanID == "" || dto.PlanRunID == "" {
			regular++
			if regular > 50 && dto.State != "running" && dto.State != "paused" && dto.State != "retrying" {
				continue
			}
		} else {
			seen := runs[dto.PlanID]
			if seen == nil {
				seen = make(map[string]bool)
				runs[dto.PlanID] = seen
			}
			if !seen[dto.PlanRunID] && len(seen) >= 30 && dto.State != "running" && dto.State != "retrying" {
				continue
			}
			seen[dto.PlanRunID] = true
		}
		out = append(out, task)
	}
	clear(tasks[len(out):])
	return out
}

func (f *Facade) reusablePlanTask(id, planID, runID string) *backgroundTask {
	if id == "" {
		return nil
	}
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	for _, task := range f.tasks {
		dto := task.snapshot()
		if dto.ID != id {
			continue
		}
		if planID != "" && dto.PlanID != "" && dto.PlanID != planID {
			continue
		}
		if runID != "" && dto.PlanRunID != "" && dto.PlanRunID != runID {
			continue
		}
		switch dto.State {
		case "paused", "retrying", "failed", "partial":
			return task
		}
	}
	return nil
}

// UpdatePlanTaskOutcome synchronizes a sync-plan target's retry/final state back
// onto its single logical task record so retries never spawn duplicate tasks.
func (f *Facade) UpdatePlanTaskOutcome(planID, runID, taskID, state string, retryCount, maxRetries int, retryAt time.Time, message string) {
	if taskID == "" {
		return
	}
	f.taskMu.Lock()
	var target *backgroundTask
	for _, task := range f.tasks {
		dto := task.snapshot()
		if dto.ID == taskID && (planID == "" || dto.PlanID == planID) && (runID == "" || dto.PlanRunID == runID) {
			target = task
			break
		}
	}
	f.taskMu.Unlock()
	if target == nil {
		return
	}
	switch state {
	case "running":
		target.setRetryAttempt(retryCount, maxRetries)
	case "retrying", "blocked":
		var nextMs int64
		if !retryAt.IsZero() {
			nextMs = retryAt.UnixMilli()
		}
		detail := strings.TrimSpace(message)
		if retryCount > 0 {
			prefix := fmt.Sprintf("第 %d/%d 次重试等待中", retryCount, maxRetries)
			if maxRetries <= 0 {
				prefix = fmt.Sprintf("第 %d 次重试等待中", retryCount)
			}
			if detail != "" {
				detail = prefix + " · " + detail
			} else {
				detail = prefix
			}
		}
		target.setRetrying(retryCount, maxRetries, nextMs, detail)
	case "failed":
		target.setFinalPlanOutcome("failed", message, retryCount, maxRetries)
	case "partial":
		target.setFinalPlanOutcome("partial", message, retryCount, maxRetries)
	case "stopped":
		target.setFinalPlanOutcome("stopped", message, retryCount, maxRetries)
	case "skipped":
		msg := strings.TrimSpace(message)
		if msg == "" {
			msg = "已手动跳过"
		}
		target.setFinalPlanOutcome("stopped", msg, retryCount, maxRetries)
	}
	f.saveTasks()
}

func (f *Facade) pausedTaskForSlug(slug string) *backgroundTask {
	if slug == "" {
		return nil
	}
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	for _, task := range f.tasks {
		dto := task.snapshot()
		if dto.State == "paused" && dto.Kind == "sync" && dto.Slug == slug &&
			(dto.LibraryKey == "" || dto.LibraryKey == libraryFingerprint(f.a.Settings.LibraryRoot)) {
			return task
		}
	}
	return nil
}

func (f *Facade) startTask(kind, title string, fn func(t *backgroundTask) error) string {
	task := f.createTask(kind, title, "")
	go func() {
		defer func() {
			if r := recover(); r != nil {
				task.finish(fmt.Errorf("任务异常：%v", r))
				f.saveTasks()
			}
		}()
		err := fn(task)
		if kind == "sync-all" && (errors.Is(err, errUserAbort) || task.context().Err() != nil) {
			task.stop()
		} else {
			task.finish(err)
		}
		f.saveTasks()
	}()
	return task.snapshot().ID
}

// StartBatchTask creates a caller-driven batch task. The runner owns the
// sequencing so long online prefetch/export work can live in the desktop
// bridge while the task center keeps showing live per-item progress.
func (f *Facade) StartBatchTask(dto TaskDTO, run func(ctx context.Context, update func(index int, patch BatchItemUpdate), progress func(percent int, detail string), paused func() bool) error) (string, error) {
	if len(dto.Batch) == 0 {
		return "", errors.New("没有可执行的项目")
	}
	task := f.createTaskRecord(dto)
	f.launchBatchTask(task, run)
	return task.snapshot().ID, nil
}

func (f *Facade) launchBatchTask(task *backgroundTask, run func(ctx context.Context, update func(index int, patch BatchItemUpdate), progress func(percent int, detail string), paused func() bool) error) {
	done := make(chan struct{})
	task.mu.Lock()
	task.workerDone = done
	task.mu.Unlock()
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				task.finish(fmt.Errorf("任务异常：%v", r))
				f.saveTasks()
			}
		}()
		err := run(task.context(), func(index int, patch BatchItemUpdate) {
			task.updateBatchItem(index, patch)
		}, func(percent int, detail string) {
			task.update(percent, detail)
		}, task.pausedNow)
		if errors.Is(err, ErrBatchPartial) {
			task.partial(err)
		} else {
			task.finish(err)
		}
		f.saveTasks()
	}()
}

func (t *backgroundTask) pausedNow() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dto.State == "paused"
}

func (t *backgroundTask) workerDoneChannel() chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.workerDone
}

// restartForResume reopens a batch task after pause, failure or manual stop.
// Worker callbacks from the previous run must be finished before this is called.
func (t *backgroundTask) restartForResume() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.dto.State {
	case "paused", "failed", "stopped", "partial":
	default:
		return false
	}
	if t.activeBaseMs <= 0 && t.dto.ElapsedMs > 0 {
		t.activeBaseMs = t.dto.ElapsedMs
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.ctx, t.cancel = ctx, cancel
	t.dto.State = "running"
	t.dto.Error = ""
	t.dto.FinishedAt = 0
	t.dto.ETAMs = 0
	t.dto.Detail = "继续更新"
	if len(t.dto.Batch) > 0 {
		done := 0
		for _, item := range t.dto.Batch {
			if item.State == "done" {
				done++
			}
		}
		t.dto.Percent = done * 100 / len(t.dto.Batch)
	} else {
		t.dto.Percent = 0
	}
	t.active = nil
	t.activeSince = time.Now()
	return true
}

// ResumeBatchTask restarts one stored online-update batch. It waits briefly for
// a previous paused worker to unwind, then reuses the existing item list so the
// user does not need to scan or rematch all chats again.
func (f *Facade) ResumeBatchTask(id string, run func(ctx context.Context, update func(index int, patch BatchItemUpdate), progress func(percent int, detail string), paused func() bool) error) (string, error) {
	f.taskMu.Lock()
	var task *backgroundTask
	for _, candidate := range f.tasks {
		if candidate.snapshot().ID == id {
			task = candidate
			break
		}
	}
	if task == nil {
		f.taskMu.Unlock()
		return "", errors.New("任务不存在")
	}
	dto := task.snapshot()
	if dto.Kind != "online-update-batch" {
		f.taskMu.Unlock()
		return "", errors.New("该任务不支持继续更新")
	}
	done := task.workerDoneChannel()
	f.taskMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			return "", errors.New("上一次更新仍在停止，请稍候再继续")
		}
	}

	f.taskMu.Lock()
	task = nil
	for _, candidate := range f.tasks {
		if candidate.snapshot().ID == id {
			task = candidate
			break
		}
	}
	if task == nil {
		f.taskMu.Unlock()
		return "", errors.New("任务不存在")
	}
	if !task.restartForResume() {
		state := task.snapshot().State
		f.taskMu.Unlock()
		return "", fmt.Errorf("任务当前不可继续（%s）", state)
	}
	f.taskMu.Unlock()
	f.launchBatchTask(task, run)
	f.saveTasks()
	return id, nil
}

// PauseBatchChild matches a regular download by task ID, with no sync plan
// owner. The global operation may belong to another task during online export.
func (f *Facade) PauseBatchChild(id string) bool {
	return f.PausePlanTask("", "", id)
}

// PauseBatchTask pauses the batch runner and the child download that is
// currently in flight, preserving both item progress and the child task record.
func (f *Facade) PauseBatchTask(id string) (bool, error) {
	f.taskMu.Lock()
	for _, task := range f.tasks {
		dto := task.snapshot()
		if dto.ID != id {
			continue
		}
		if dto.Kind != "online-update-batch" {
			f.taskMu.Unlock()
			return false, errors.New("仅批量在线更新支持暂停")
		}
		if dto.State != "running" {
			f.taskMu.Unlock()
			return false, errors.New("该任务当前不可暂停")
		}
		task.pause()
		task.mu.Lock()
		task.dto.Detail = "批量更新已暂停，可继续更新"
		task.dto.Error = task.dto.Detail
		task.mu.Unlock()
		f.taskMu.Unlock()
		f.saveTasks()

		for _, row := range dto.Batch {
			if row.State == "running" && f.PauseBatchChild(row.TaskID) {
				break
			}
		}
		// Give a paused child a moment to report its final per-chat state so the
		// detail page does not briefly show the old "downloading" row.
		if done := task.workerDoneChannel(); done != nil {
			select {
			case <-done:
			case <-time.After(1200 * time.Millisecond):
			}
		}
		return true, nil
	}
	f.taskMu.Unlock()
	return false, errors.New("找不到任务")
}

// WaitBatchWorker waits for the previous batch runner to stop before a retry
// or resume uses the same child download.
func (f *Facade) WaitBatchWorker(id string, timeout time.Duration) error {
	f.taskMu.Lock()
	var done chan struct{}
	for _, task := range f.tasks {
		if task.snapshot().ID == id {
			done = task.workerDoneChannel()
			break
		}
	}
	f.taskMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return errors.New("上一次更新仍在停止，请稍候再继续")
	}
}

func (f *Facade) Tasks() []TaskDTO {
	f.taskMu.Lock()
	out := make([]TaskDTO, 0, len(f.tasks))
	for _, t := range f.tasks {
		out = append(out, t.snapshot())
	}
	f.taskMu.Unlock()
	// Legacy records may need to read result.json. Never hold the task list
	// lock while doing filesystem I/O, which can otherwise stall task controls.
	for i := range out {
		f.displayTask(&out[i], false)
	}
	return out
}

// taskDetails returns raw records for persistence. Display derivations must
// never be written back, otherwise a restart would treat this run's increment
// as the engine's full-chat counters.
func (f *Facade) taskDetails() []TaskDetailDTO {
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	out := make([]TaskDetailDTO, 0, len(f.tasks))
	for _, t := range f.tasks {
		out = append(out, t.detail())
	}
	return out
}

// displayTask rewrites a sync task's engine counters into this run's increment.
// The stored plan is fixed when the task starts, and the engine baseline covers
// every media file that already existed at that moment. All values are derived
// on a copy: writes back into the task record caused the composition to
// oscillate between derived and raw values on every poll.
func (f *Facade) displayTask(d *TaskDTO, allowSource bool) {
	if d == nil || (d.Kind != "sync" && d.Kind != "sync-all" && d.Kind != "sync-plan") {
		return
	}
	// A live plan has not scanned its media yet. Treating it as a legacy
	// record would turn unknown totals into a completed, empty download plan.
	if d.Kind == "sync-plan" && d.State == "running" && !d.PlanKnown {
		return
	}
	var src [4]int
	srcLoaded := false
	source := func() [4]int {
		if !srcLoaded {
			// List polling must remain independent of source.json size; detailed
			// legacy composition can be recovered on demand in TaskDetail.
			if allowSource {
				src = f.sourceMediaComposition(d.Slug)
			}
			srcLoaded = true
		}
		return src
	}
	planCounts := [4]int{d.Images, d.Videos, d.Audio, d.Files}
	// Records written before the preview plan existed only have engine counters.
	// Treat the last snapshot as the starting point so they also show what is
	// still missing, starting from zero.
	// Before plan snapshots existed, some records retained type counters but
	// no plan total. A known, empty snapshot is different: it means zero work.
	legacy := !d.PlanKnown && d.PlanTotal <= 0
	if d.PlanKnown && d.PlanTotal <= 0 && planCounts[0]+planCounts[1]+planCounts[2]+planCounts[3] > 0 {
		legacy = true
	}
	if legacy {
		d.PlanKnown = true
		planTotal := d.Total - d.Done
		if planTotal < 0 {
			planTotal = 0
		}
		planBytes := d.TotalBytes - d.Bytes
		if planBytes < 0 {
			planBytes = 0
		}
		finished := planTotal == 0 && d.Done > 0
		if finished {
			planTotal = d.Total
			planBytes = d.TotalBytes
		}
		if planTotal <= 0 {
			if planCounts[0]+planCounts[1]+planCounts[2]+planCounts[3] == 0 {
				planCounts = source()
			}
			planCounts = normalizePlanComposition(allocateComposition(planCounts, d.Total), d.Total)
			d.Images, d.Videos, d.Audio, d.Files = planCounts[0], planCounts[1], planCounts[2], planCounts[3]
			d.DoneImages, d.DoneVideos, d.DoneAudio, d.DoneFiles = 0, 0, 0, 0
			d.DoneStats = true
			return
		}
		if planCounts[0]+planCounts[1] == 0 {
			if s := source(); s[0]+s[1] > 0 {
				planCounts = s
			}
		}
		planCounts = normalizePlanComposition(allocateComposition(planCounts, planTotal), planTotal)
		d.Images, d.Videos, d.Audio, d.Files = planCounts[0], planCounts[1], planCounts[2], planCounts[3]
		d.Total = planTotal
		d.TotalBytes = planBytes
		if finished {
			d.Done = planTotal
			d.Bytes = planBytes
			d.Percent = 100
			doneCounts := planCounts
			d.DoneImages, d.DoneVideos, d.DoneAudio, d.DoneFiles = doneCounts[0], doneCounts[1], doneCounts[2], doneCounts[3]
		} else if d.State != "running" {
			d.Done = 0
			d.Bytes = 0
			d.Percent = 0
			d.DoneImages, d.DoneVideos, d.DoneAudio, d.DoneFiles = 0, 0, 0, 0
		}
		d.DoneStats = true
		return
	}

	planTotal := max(0, d.PlanTotal)
	planCounts = normalizePlanComposition(allocateComposition(planCounts, planTotal), planTotal)

	rawDone, rawBytes := d.Done, d.Bytes
	baseTotal, baseBytes := d.BaselineTotal, d.BaselineBytes
	done := rawDone - baseTotal
	if done < 0 {
		done = 0
	}
	if done > planTotal {
		done = planTotal
	}
	bytes := rawBytes - baseBytes
	if bytes < 0 {
		bytes = 0
	}
	planBytes := d.PlanBytes
	if planBytes < 0 {
		planBytes = 0
	}
	if planTotal == 0 {
		bytes = 0
	}
	if planBytes > 0 && bytes > planBytes {
		bytes = planBytes
	}

	d.Done = done
	d.Bytes = bytes
	d.Total = planTotal
	d.TotalBytes = planBytes
	// Progress follows downloaded bytes whenever the plan size is known; the
	// media count is not a proxy for progress (a few large videos dominate).
	d.Percent = 0
	if planBytes > 0 {
		d.Percent = int(float64(bytes)*100/float64(planBytes) + 0.5)
	} else if planTotal > 0 {
		d.Percent = int(float64(done)*100/float64(planTotal) + 0.5)
	}
	if d.Percent > 100 {
		d.Percent = 100
	}
	d.Images, d.Videos, d.Audio, d.Files = planCounts[0], planCounts[1], planCounts[2], planCounts[3]
	doneCounts := allocateComposition(planCounts, done)
	d.DoneImages, d.DoneVideos, d.DoneAudio, d.DoneFiles = doneCounts[0], doneCounts[1], doneCounts[2], doneCounts[3]
	d.DoneStats = true
	d.PlanKnown = true
	if d.State == "done" {
		d.Percent = 100
	}
}

// normalizePlanComposition makes a plan's type counts sum exactly to its
// total. Media types outside image/video/audio (locations, polls, …) are
// downloaded as plain files, so they are folded into the file count.
func normalizePlanComposition(plan [4]int, total int) [4]int {
	if total <= 0 {
		return [4]int{}
	}
	sum := plan[0] + plan[1] + plan[2] + plan[3]
	if sum == total {
		return plan
	}
	delta := total - sum
	if delta > 0 {
		plan[3] += delta
		return plan
	}
	deficit := -delta
	plan[3] -= deficit
	if plan[3] < 0 {
		deficit = -plan[3]
		plan[3] = 0
		for i := 0; i < 3 && deficit > 0; i++ {
			take := min(plan[i], deficit)
			plan[i] -= take
			deficit -= take
		}
	}
	return plan
}

// allocateComposition splits an exact count across media types without ever
// exceeding the plan and always summing to the requested target.
func allocateComposition(plan [4]int, target int) [4]int {
	total := plan[0] + plan[1] + plan[2] + plan[3]
	if total <= 0 || target <= 0 {
		return [4]int{}
	}
	if target >= total {
		return plan
	}
	var out [4]int
	used := 0
	for i := 0; i < 4; i++ {
		part := plan[i] * target / total
		if part > plan[i] {
			part = plan[i]
		}
		out[i] = part
		used += part
	}
	for used < target {
		added := false
		for i := 0; i < 4 && used < target; i++ {
			if out[i] < plan[i] {
				out[i]++
				used++
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out
}

// sourceMediaComposition counts every media message in result.json by type.
// It is the task plan for a legacy download that started from an empty TAK
// media directory, and is scaled down when the task plan was smaller.
func (f *Facade) sourceMediaComposition(slug string) [4]int {
	var out [4]int
	b, err := os.ReadFile(f.a.sourcePath(slug))
	if err != nil {
		return out
	}
	var root struct {
		Messages []map[string]any `json:"messages"`
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if dec.Decode(&root) != nil {
		return out
	}
	for _, m := range root.Messages {
		mt := strings.ToLower(archive.AnyString(m["media_type"]))
		if mt == "" {
			continue
		}
		switch mt {
		case "photo":
			out[0]++
		case "video_file", "video_message", "animation":
			out[1]++
		case "voice_message", "audio_file":
			out[2]++
		default:
			out[3]++
		}
	}
	return out
}

// scaleComposition distributes a known composition to an exact total. Used for
// legacy tasks whose original preview plan was not persisted.
func scaleComposition(values [4]int, target int) [4]int {
	sum := values[0] + values[1] + values[2] + values[3]
	if sum <= 0 || target <= 0 {
		return [4]int{}
	}
	if sum == target {
		return values
	}
	var out [4]int
	used := 0
	for i := 0; i < 3; i++ {
		out[i] = (values[i]*target + sum/2) / sum
		used += out[i]
	}
	out[3] = target - used
	if out[3] < 0 {
		out[3] = 0
	}
	return out
}

// A current preview is authoritative, including audio-only and file-only
// plans. Legacy records are handled separately by displayTask.
func (f *Facade) effectivePlanComposition(slug string, total, images, videos, audio, files int) [4]int {
	return [4]int{images, videos, audio, files}
}

func (f *Facade) TaskDetail(id string) (TaskDetailDTO, error) {
	f.taskMu.Lock()
	for _, t := range f.tasks {
		t.mu.Lock()
		match := t.dto.ID == id
		t.mu.Unlock()
		if !match {
			continue
		}
		d := t.detail()
		f.taskMu.Unlock()
		sameLibrary := d.LibraryKey == "" || d.LibraryKey == f.LibraryKey()
		if d.Kind == "sync" || d.Kind == "sync-all" {
			f.displayTask(&d.TaskDTO, sameLibrary && d.Slug != "")
			if sameLibrary && d.Slug != "" && len(d.Completed) == 0 && d.State != "running" {
				d.Completed = f.recentWorkspaceMedia(d.Slug, 5)
				d.RecordsComplete = false
			}
		}
		if d.Kind == "sync-plan" {
			f.displayTask(&d.TaskDTO, false)
		}
		// Task records written by older builds do not carry the type-specific
		// metadata. Recover it from the workspace on demand so the detail view
		// still shows chat id, counts and media composition.
		if sameLibrary && d.Kind != "sync" && d.Kind != "sync-all" && d.Kind != "sync-plan" && len(d.Batch) == 0 &&
			(d.ChatID == "" || d.Messages == 0 || d.Media == 0 || d.Images+d.Videos+d.Audio+d.Files == 0 ||
				(d.TotalBytes == 0 && (d.Kind == "import-official" || d.Kind == "export"))) {
			if meta, ok := f.a.workspaceMetaForTask(d.Slug, d.ChatID, d.ChatType); ok && (d.ChatID == "" || d.ChatID == meta.Chat.ID) && CompatibleChatTypes(d.ChatType, meta.Chat.Type) {
				if d.Slug == "" {
					d.Slug = meta.Slug
				}
				if d.Chat == "" {
					d.Chat = meta.Chat.Name
				}
				if d.ChatID == "" {
					d.ChatID = meta.Chat.ID
				}
				if d.ChatType == "" {
					d.ChatType = meta.Chat.Type
				}
				if d.Messages == 0 {
					d.Messages = meta.MessageCount
				}
				if d.Media == 0 {
					d.Media = meta.MediaCount
				}
				img, vid, aud, fl := f.a.workspaceReportStats(meta.Slug)
				if d.Images == 0 {
					d.Images = img
				}
				if d.Videos == 0 {
					d.Videos = vid
				}
				if d.Audio == 0 {
					d.Audio = aud
				}
				if d.Files == 0 {
					d.Files = fl
				}
				if d.TotalBytes == 0 && (d.Kind == "import-official" || d.Kind == "export") {
					d.TotalBytes = f.a.workspaceSize(meta.Slug)
				}
				if d.Source == "" && d.Kind == "import-official" && len(meta.OfficialExports) > 0 {
					root := filepath.FromSlash(meta.OfficialExports[0].Root)
					if !filepath.IsAbs(root) {
						root = filepath.Join(f.a.workspaceDir(meta.Slug), root)
					}
					d.Source = root
				}
			}
		}
		return d, nil
	}
	f.taskMu.Unlock()
	return TaskDetailDTO{}, fmt.Errorf("任务不存在")
}

// recentWorkspaceMedia backfills the completed list for tasks recorded before
// per-file progress was persisted. The files are real workspace media, not a
// synthetic placeholder.
func (f *Facade) recentWorkspaceMedia(slug string, limit int) []TaskProgress {
	if f.a == nil || slug == "" || limit <= 0 {
		return nil
	}
	type recentFile struct {
		name string
		size int64
		mod  time.Time
	}
	files := make([]recentFile, 0, 32)
	for _, dir := range []string{f.a.mediaDir(slug), f.a.filesDir(slug)} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			files = append(files, recentFile{name: entry.Name(), size: info.Size(), mod: info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > limit {
		files = files[:limit]
	}
	out := make([]TaskProgress, 0, len(files))
	for _, file := range files {
		out = append(out, TaskProgress{
			Name: file.name, Kind: archive.MediaKind(file.name), Done: true, Percent: 100,
			Expected: file.size, Transferred: file.size, ElapsedMs: -1,
		})
	}
	return out
}

func (f *Facade) ClearFinishedTasks() {
	f.taskMu.Lock()
	kept := f.tasks[:0]
	for _, t := range f.tasks {
		if state := t.snapshot().State; state == "running" || state == "paused" || state == "retrying" {
			kept = append(kept, t)
		}
	}
	f.tasks = kept
	f.taskMu.Unlock()
	f.saveTasks()
}

// ClearAllTasks preserves running work and scheduled retries. Archive
// files and workspace data are untouched.
func (f *Facade) ClearAllTasks() {
	f.taskMu.Lock()
	kept := f.tasks[:0]
	for _, t := range f.tasks {
		if state := t.snapshot().State; state == "running" || state == "retrying" {
			kept = append(kept, t)
		}
	}
	f.tasks = kept
	f.taskMu.Unlock()
	f.saveTasks()
}

// DeleteTask removes one finished task record. It never touches archive files.
func (f *Facade) DeleteTask(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("缺少任务标识")
	}
	f.taskMu.Lock()
	kept := f.tasks[:0]
	removed := false
	for _, t := range f.tasks {
		dto := t.snapshot()
		if dto.ID == id {
			if dto.State == "running" || dto.State == "retrying" {
				f.taskMu.Unlock()
				return errors.New("进行中或等待重试的任务不能删除记录，请先暂停或结束任务")
			}
			removed = true
			continue
		}
		kept = append(kept, t)
	}
	f.tasks = kept
	f.taskMu.Unlock()
	if !removed {
		return errors.New("找不到任务")
	}
	f.saveTasks()
	return nil
}

func (f *Facade) taskStorePath() string {
	if f.a == nil || f.a.ConfigDir == "" {
		return ""
	}
	return filepath.Join(f.a.ConfigDir, "tasks.json")
}

func (f *Facade) saveTasks() {
	// Serialize snapshot creation as well as the write: an older snapshot must
	// never rename over a newer one when saves finish out of order.
	f.taskSaveMu.Lock()
	defer f.taskSaveMu.Unlock()
	path := f.taskStorePath()
	if path == "" {
		return
	}
	tasks := f.taskDetails()
	writeTaskHistory(path, tasks)
}

// Keep an independent, compact copy of task identities and states. It
// deliberately omits the large speed samples and per-file history.
func writeTaskHistory(path string, tasks []TaskDetailDTO) {
	b, err := json.Marshal(tasks)
	if err != nil || platform.AtomicWriteFile(path, b, 0600) != nil {
		return
	}
	summary := make([]TaskDTO, len(tasks))
	for i := range tasks {
		summary[i] = tasks[i].TaskDTO
		summary[i].RecordsComplete = false
	}
	if data, err := json.Marshal(summary); err == nil {
		if err := platform.AtomicWriteFile(path+".bak", data, 0600); err != nil {
			// A stale backup must not resurrect intentionally cleared records.
			_ = os.Remove(path + ".bak")
		}
	}
}

func (f *Facade) loadTasks() {
	path := f.taskStorePath()
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var stored []TaskDetailDTO
	if json.Unmarshal(b, &stored) != nil || stored == nil {
		backup, readErr := os.ReadFile(path + ".bak")
		stored = nil
		if readErr != nil || json.Unmarshal(backup, &stored) != nil || stored == nil {
			return
		}
	}
	f.taskMu.Lock()
	seenPaused := map[string]bool{}
	changed := false
	for _, detail := range stored {
		dto := detail.TaskDTO
		if dto.State == "running" {
			dto.State = "failed"
			dto.Error = "应用上次退出时任务未完成"
			dto.SpeedNow = 0
			dto.ETAMs = 0
			if dto.FinishedAt == 0 {
				dto.FinishedAt = dto.StartedAt
			}
		}
		// Older builds created a fresh paused task each time a download was
		// resumed. Keep only the newest paused row per chat so the list reflects
		// one logical download.
		if dto.State == "paused" && dto.Slug != "" && dto.Kind != "sync-plan" {
			key := dto.LibraryKey + "\x00" + dto.Slug
			if seenPaused[key] {
				changed = true
				continue
			}
			seenPaused[key] = true
		}
		if len(detail.Completed) == 0 && dto.Done > 0 {
			dto.RecordsComplete = false
		}
		f.tasks = append(f.tasks, &backgroundTask{
			dto:          dto,
			series:       detail.Series,
			active:       detail.Active,
			completed:    detail.Completed,
			activeBaseMs: dto.ElapsedMs,
		})
	}
	f.taskMu.Unlock()
	if changed {
		f.saveTasks()
	}
}

func (f *Facade) StartImportJSON(paths []string) (string, error) {
	if len(paths) == 0 {
		return "", fmt.Errorf("没有选择文件")
	}
	return f.startTask("import-json", fmt.Sprintf("导入 %d 个 result.json", len(paths)), func(t *backgroundTask) error {
		if dir := filepath.Dir(paths[0]); dir != "" {
			t.setInfo("", "", dir, "", 0, 0)
		}
		t.fileProgress(0, len(paths))
		var firstErr error
		ok := 0
		for i, p := range paths {
			t.fileProgress(i, len(paths))
			t.update(i*100/len(paths), filepath.Base(p))
			meta, _, err := f.a.importResultJSONMode(p, false)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", filepath.Base(p), err)
				}
				continue
			}
			if len(paths) == 1 {
				t.setWorkspace(meta.Slug, meta.Chat)
				t.setChat(meta.Chat.Name)
				t.setInfo(meta.Chat.ID, "", "", "", meta.MessageCount, meta.MediaCount)
			}
			ok++
			t.fileProgress(i+1, len(paths))
		}
		if firstErr != nil {
			return fmt.Errorf("成功 %d/%d：%w", ok, len(paths), firstErr)
		}
		t.update(100, fmt.Sprintf("已导入 %d 个聊天", ok))
		return nil
	}), nil
}

func (f *Facade) StartImportOfficial(folder, slug, mode string) (string, error) {
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return "", fmt.Errorf("所选目录无效")
	}
	return f.startTask("import-official", "导入官方 ChatExport", func(t *backgroundTask) error {
		t.setInfo("", mode, folder, "", 0, 0)
		if name := strings.TrimSpace(filepath.Base(folder)); name != "" && name != "." {
			t.setChat(name)
		}
		if slug != "" {
			if meta, err := f.a.readWorkspaceMeta(slug); err == nil {
				t.setWorkspace(slug, meta.Chat)
				t.setChat(meta.Chat.Name)
				t.setInfo(meta.Chat.ID, mode, folder, "", meta.MessageCount, meta.MediaCount)
			}
		}
		t.update(5, "分析导出目录")
		chat, err := f.importOfficial(folder, slug, mode, func(meta archive.OfficialExportMeta) {
			t.setChat(meta.Name)
			t.setInfo("", mode, folder, "", meta.MessageCount, meta.MediaFiles)
			t.setMediaStats(meta.Images, meta.Videos, meta.Audio, meta.Files)
			t.setTotalBytes(meta.TotalBytes)
			t.update(10, fmt.Sprintf("统计完成 · %s · %d 条消息 · %d 个媒体", humanBytes(meta.TotalBytes), meta.MessageCount, meta.MediaFiles))
		}, func(p OperationProgress) {
			pct := p.Percent
			if pct <= 0 {
				pct = 20
				if p.Total > 0 {
					pct = 20 + int(p.Current*78/p.Total)
				}
				if pct > 98 {
					pct = 98
				}
			}
			detail := strings.TrimSpace(p.Stage)
			if strings.TrimSpace(p.Detail) != "" {
				detail += " · " + p.Detail
			}
			if p.FilesTotal > 0 {
				t.copyStats(p.Current, p.Total, p.FilesDone, p.FilesTotal, pct, detail)
			} else {
				t.update(pct, detail)
			}
		})
		if err != nil {
			return err
		}
		t.setChat(chat.Name)
		t.setWorkspace(chat.Slug, Chat{ID: chat.ID, Type: chat.Type})
		t.setInfo(chat.ID, mode, folder, "", chat.Messages, chat.Media)
		if img, vid, aud, fl := f.a.workspaceReportStats(chat.Slug); img+vid+aud+fl > 0 {
			t.setMediaStats(img, vid, aud, fl)
		}
		t.update(100, "已登记："+chat.Name)
		return nil
	}), nil
}

// workspaceReportStats reads the media breakdown written by the last build.
func (a *App) workspaceReportStats(slug string) (images, videos, audio, files int) {
	b, err := os.ReadFile(filepath.Join(a.workspaceDir(slug), "archive-report.json"))
	if err != nil {
		return 0, 0, 0, 0
	}
	var report struct {
		Stats struct {
			Images int `json:"images"`
			Videos int `json:"videos"`
			Audio  int `json:"audio"`
			Files  int `json:"files"`
		} `json:"stats"`
	}
	if json.Unmarshal(b, &report) != nil {
		return 0, 0, 0, 0
	}
	return report.Stats.Images, report.Stats.Videos, report.Stats.Audio, report.Stats.Files
}

func (a *App) workspaceMetaForTask(slug, id, kind string) (WorkspaceMeta, bool) {
	if slug != "" {
		meta, err := a.readWorkspaceMeta(slug)
		return meta, err == nil
	}
	if id == "" {
		return WorkspaceMeta{}, false
	}
	var match WorkspaceMeta
	for _, meta := range a.listWorkspaces() {
		if meta.Chat.ID != id || !CompatibleChatTypes(kind, meta.Chat.Type) {
			continue
		}
		if match.Slug != "" {
			return WorkspaceMeta{}, false
		}
		match = meta
	}
	return match, match.Slug != ""
}

// workspaceSize sums the files an export would copy. Directory entries are
// metadata-only, so this stays fast even for large archives on a local disk.
func (a *App) workspaceSize(slug string) int64 {
	ws := a.workspaceDir(slug)
	if ws == "" {
		return 0
	}
	var total int64
	for _, dir := range []string{a.mediaDir(slug), a.filesDir(slug), filepath.Join(ws, "source"), filepath.Join(ws, "official_exports")} {
		_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, er := d.Info(); er == nil && info.Size() > 0 {
				total += info.Size()
			}
			return nil
		})
	}
	return total
}

func (f *Facade) StartExportChat(slug, dstRoot string) (string, error) {
	return f.startTask("export", "导出聊天："+slug, func(t *backgroundTask) error {
		name := slug
		var target Chat
		messages, media := 0, 0
		if meta, err := f.a.readWorkspaceMeta(slug); err == nil {
			name = meta.Chat.Name
			target = meta.Chat
			messages = meta.MessageCount
			media = meta.MediaCount
		}
		t.setChat(name)
		t.setWorkspace(slug, target)
		t.setTitle("导出聊天：" + name)
		t.setInfo(target.ID, "", f.a.Settings.LibraryRoot, dstRoot, messages, media)
		if img, vid, aud, fl := f.a.workspaceReportStats(slug); img+vid+aud+fl > 0 {
			t.setMediaStats(img, vid, aud, fl)
		}
		t.update(5, "统计聊天数据")
		if total := f.a.workspaceSize(slug); total > 0 {
			t.setTotalBytes(total)
		}
		t.update(15, "复制聊天文件")
		if err := f.ExportChat(slug, dstRoot); err != nil {
			return err
		}
		t.update(100, "导出完成")
		return nil
	}), nil
}

func (f *Facade) StartRefreshWeb(slug string) (string, error) {
	if !validWorkspaceSlug(slug) {
		return "", errors.New("无效的聊天标识")
	}
	return f.startTask("refresh", "重建网页："+slug, func(t *backgroundTask) error {
		f.rebuildMu.Lock()
		defer f.rebuildMu.Unlock()
		if _, err := checkedWorkspaceDir(f.a.Settings.LibraryRoot, slug); err != nil {
			return err
		}
		name := slug
		var target Chat
		messages, media := 0, 0
		if meta, err := f.a.readWorkspaceMeta(slug); err == nil {
			name = meta.Chat.Name
			target = meta.Chat
			messages = meta.MessageCount
			media = meta.MediaCount
		}
		t.setChat(name)
		t.setWorkspace(slug, target)
		t.setTitle("重建网页：" + name)
		t.setInfo(target.ID, "", f.a.workspaceDir(slug), "", messages, media)
		if img, vid, aud, fl := f.a.workspaceReportStats(slug); img+vid+aud+fl > 0 {
			t.setMediaStats(img, vid, aud, fl)
		}
		arc, err := f.a.buildWorkspaceWithCovers(t.context(), slug, true, true, func(p OperationProgress) {
			t.update(p.Percent, p.Stage+" · "+p.Detail)
		})
		if err != nil {
			return err
		}
		if missing := arc.Stats.MissingImagePreviews + arc.Stats.MissingVideoPreviews; missing > 0 {
			t.update(100, fmt.Sprintf("网页已重建，仍有 %d 个封面未生成", missing))
			return nil
		}
		t.update(100, "网页已重建："+name)
		return nil
	}), nil
}

func (f *Facade) StartRefreshAllWeb() (string, error) {
	if err := f.a.guardWritable(); err != nil {
		return "", err
	}
	return f.startTask("refresh-all", "重建全部网页", func(t *backgroundTask) error {
		f.rebuildMu.Lock()
		defer f.rebuildMu.Unlock()
		ctx := t.context()
		list, err := f.a.readWorkspaces()
		if err != nil {
			return fmt.Errorf("读取档案库聊天列表：%w", err)
		}
		if len(list) == 0 {
			return fmt.Errorf("没有可重建的聊天")
		}
		t.setInfo("", "", "", f.a.Settings.LibraryRoot, 0, 0)
		t.fileProgress(0, len(list))
		var failures []string
		remainingCovers, webOnly := 0, 0
		for i, m := range list {
			if err := ctx.Err(); err != nil {
				return err
			}
			label := fmt.Sprintf("第 %d/%d 个聊天 · %s", i+1, len(list), m.Chat.Name)
			t.update(i*100/len(list), label)
			arc, err := f.a.rebuildWorkspaceWebAndCovers(ctx, m.Slug, func(p OperationProgress) {
				t.update(min(99, (i*100+p.Percent)/len(list)), label+" · "+p.Stage+" · "+p.Detail)
			})
			if err != nil {
				failures = append(failures, m.Chat.Name+"："+err.Error())
			} else if arc == nil {
				webOnly++
			} else {
				remainingCovers += arc.Stats.MissingImagePreviews + arc.Stats.MissingVideoPreviews
			}
			t.fileProgress(i+1, len(list))
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		t.update(99, "刷新档案库首页")
		if err := f.a.buildLibrary(); err != nil {
			return err
		}
		detail := fmt.Sprintf("完成 %d 个聊天，失败 %d 个", len(list)-len(failures), len(failures))
		if webOnly > 0 {
			detail += fmt.Sprintf("，%d 个无可用源数据，仅刷新网页", webOnly)
		}
		if remainingCovers > 0 {
			detail += fmt.Sprintf("，仍有 %d 张封面未生成", remainingCovers)
		}
		t.update(100, detail)
		if len(failures) > 0 {
			return fmt.Errorf("%d 个聊天重建失败：%s", len(failures), strings.Join(failures, "；"))
		}
		return nil
	}), nil
}

// A web-only archive still has enough data to rebuild its pages, but not to
// reliably reconcile media against an export. Do not fall back on read errors
// from an existing source, which would hide corruption or a NAS outage.
func (a *App) rebuildWorkspaceWebAndCovers(ctx context.Context, slug string, progress func(OperationProgress)) (*Archive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return nil, err
	}
	if _, err := os.Stat(a.sourcePath(slug)); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if !a.hasOfficialExport(slug) {
			if progress != nil {
				progress(OperationProgress{Stage: "仅刷新网页", Detail: "没有可用源数据，使用已有归档数据"})
			}
			return nil, a.refreshWorkspaceWeb(slug)
		}
	}
	return a.buildWorkspaceWithCovers(ctx, slug, false, true, progress)
}

// Refresh each chat before moving on, including the last interrupted one.
func (f *Facade) StartSyncAllMissing() (string, error) {
	f.mu.Lock()
	if f.op != nil || f.bulkDownloading || f.hasRunningTasks() {
		f.mu.Unlock()
		return "", ErrOperationRunning
	}
	if f.a.Settings.LibraryRoot == "" || f.remoteSuspended {
		f.mu.Unlock()
		return "", ErrLibraryIdentity
	}
	a := appAtLibrary(f.a, f.a.Settings.LibraryRoot)
	library := f.libLock
	f.mu.Unlock()
	var targets []WorkspaceMeta
	for _, m := range a.listWorkspaces() {
		if m.MissingCount > 0 && fileExists(a.sourcePath(m.Slug)) {
			targets = append(targets, m)
		}
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("没有缺失媒体的聊天")
	}
	var planImages, planVideos, planAudio, planFiles int
	var planBytes int64
	var knownCount int
	var planTotal int
	items := make([]TaskBatchItemDTO, len(targets))
	for i, m := range targets {
		items[i] = TaskBatchItemDTO{Slug: m.Slug, Name: m.Chat.Name, ChatID: m.Chat.ID, ChatType: m.Chat.Type, Status: "等待下载"}
		if plan, _, err := a.estimateMissingPlan(m.Slug); err == nil {
			items[i].TotalMedia, items[i].TotalBytes = plan.Total, plan.KnownBytes
			planImages += plan.Images
			planVideos += plan.Videos
			planAudio += plan.Audio
			planFiles += plan.Files
			planBytes += plan.KnownBytes
			knownCount += plan.KnownCount
			planTotal += plan.Total
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.libLock != library || f.remoteSuspended || filepath.Clean(f.a.Settings.LibraryRoot) != a.Settings.LibraryRoot {
		return "", ErrLibraryIdentity
	}
	if f.op != nil || f.bulkDownloading || f.hasRunningTasks() {
		return "", ErrOperationRunning
	}
	f.bulkDownloading = true
	return f.startTask("sync-all", fmt.Sprintf("批量下载缺失（%d 个聊天）", len(targets)), func(t *backgroundTask) error {
		defer func() {
			f.mu.Lock()
			f.bulkDownloading = false
			f.mu.Unlock()
		}()
		t.setBatch(items)
		t.setTransferConfig(a.Settings)
		t.setDownloadPlan(planTotal, planBytes, planImages, planVideos, planAudio, planFiles)
		t.fileProgress(0, len(targets))
		failures := 0
		ctx, cancel := context.WithCancel(t.context())
		defer cancel()
		if f.webLifetime != nil {
			stop := context.AfterFunc(f.webLifetime, cancel)
			defer stop()
		}
		for i, m := range targets {
			if ctx.Err() != nil {
				return errUserAbort
			}
			t.setChat(m.Chat.Name)
			t.setPhase("downloading", 100, m.Chat.Name)
			t.updateBatchItem(i, BatchItemUpdate{State: "running", Status: "下载中"})
			t.update(i*100/len(targets), m.Chat.Name)
			t.fileProgress(i, len(targets))
			before := t.snapshot()
			item := items[i]
			rep := &eventReporter{opID: "sync-all", emit: func(_ string, data any) {
				switch p := data.(type) {
				case OperationDTO:
					t.update(-1, p.Stage)
				case DownloadSnapshot:
					// Engine snapshots include the chat's previously archived files.
					// Count only this chat's increment, plus preceding chats.
					p.Done = before.Done + min(item.TotalMedia, max(0, p.Done-max(0, p.Total-item.TotalMedia)))
					p.Bytes = before.Bytes + min(item.TotalBytes, max(0, p.Bytes-max(0, p.KnownBytes-item.TotalBytes)))
					p.Total, p.TotalBytes = planTotal, planBytes
					// The child ETA only covers this chat. Use the same batch
					// denominator as the progress bar for the remaining time.
					p.ETAMs = estimateOverallETA(downloadPlan{Total: planTotal, KnownCount: knownCount, KnownBytes: planBytes},
						p.Done, p.Bytes, p.SpeedNow, time.Duration(before.ElapsedMs+p.ElapsedMs)*time.Millisecond).Milliseconds()
					t.updateDownload(p)
				}
			}}
			rep.Phase(ctx, "sync", "同步缺失媒体", m.Chat.Name)
			syncErr := a.smartSyncCtx(ctx, m.Slug, rep)
			t.setBatchItemStatus(i, "正在更新网页")
			_, webErr := f.finalizeDownload(a, m.Slug, t, "")
			if ctx.Err() != nil || errors.Is(syncErr, errUserAbort) || errors.Is(syncErr, context.Canceled) {
				t.updateBatchItem(i, BatchItemUpdate{State: "stopped", Status: "已终止", Error: t.snapshot().WebWarning})
				return errUserAbort
			}
			if err := errors.Join(syncErr, webErr); err != nil {
				status := "同步失败"
				if syncErr == nil {
					status = "网页更新失败"
				}
				t.updateBatchItem(i, BatchItemUpdate{State: "failed", Status: status, Error: err.Error()})
				failures++
			} else {
				t.updateBatchItem(i, BatchItemUpdate{State: "done", Status: "已完成", Error: t.snapshot().WebWarning})
				t.mu.Lock()
				t.dto.Done, t.dto.Bytes = before.Done+item.TotalMedia, before.Bytes+item.TotalBytes
				t.mu.Unlock()
			}
			t.update((i+1)*100/len(targets), m.Chat.Name)
			t.fileProgress(i+1, len(targets))
		}
		if ctx.Err() != nil {
			return errUserAbort
		}
		if failures > 0 {
			return fmt.Errorf("%d/%d 个聊天同步失败", failures, len(targets))
		}
		t.update(100, fmt.Sprintf("完成 %d 个聊天的同步", len(targets)))
		return nil
	}), nil
}

func (f *Facade) StartMergeLibrary(srcRoot string) (string, error) {
	srcRoot = strings.TrimSpace(srcRoot)
	if srcRoot == "" {
		return "", fmt.Errorf("缺少源档案库目录")
	}
	if strings.EqualFold(filepath.Clean(srcRoot), filepath.Clean(f.a.Settings.LibraryRoot)) {
		return "", fmt.Errorf("不能把档案库与自身合并")
	}
	if !looksLikeLibrary(srcRoot) {
		return "", fmt.Errorf("所选目录不是 TelegramArchiveKit 档案库")
	}
	return f.startTask("merge", "合并档案库", func(t *backgroundTask) error {
		slugs := librarySourceChats(srcRoot)
		if len(slugs) == 0 {
			return fmt.Errorf("源档案库没有可合并的聊天")
		}
		t.setInfo("", "", srcRoot, f.a.Settings.LibraryRoot, 0, 0)
		t.fileProgress(0, len(slugs))
		ok := 0
		for i, slug := range slugs {
			t.update(i*100/len(slugs), slug)
			t.fileProgress(i, len(slugs))
			if _, err := f.a.copyChatFromLibrary(srcRoot, slug); err != nil {
				continue
			}
			ok++
			t.fileProgress(i+1, len(slugs))
		}
		if err := f.a.buildLibrary(); err != nil {
			return err
		}
		f.a.rememberLibrary(srcRoot)
		t.update(100, fmt.Sprintf("合并 %d/%d 个聊天", ok, len(slugs)))
		return nil
	}), nil
}
