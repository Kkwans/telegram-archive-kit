package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"telegramarchivekit/internal/platform"
)

const skippedMediaFileName = "skipped-media.json"

var skippedMediaMu sync.Mutex

// skippedMediaApp snapshots App settings under f.mu so skip/restore calls
// preserve ExpectedLibraryID without racing concurrent settings changes.
func (f *Facade) skippedMediaApp() (*App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.a == nil || f.a.Settings.LibraryRoot == "" {
		return nil, errors.New("当前尚未选择档案库")
	}
	return appAtLibrary(f.a, f.a.Settings.LibraryRoot), nil
}

// SkippedMediaEntry records one message's media permanently ignored by the user.
type SkippedMediaEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Reason    string `json:"reason,omitempty"`
	SkippedAt int64  `json:"skippedAt"`
}

type skippedMediaFile struct {
	Version int                 `json:"version"`
	Items   []SkippedMediaEntry `json:"items"`
}

// PendingMediaItem describes one missing media file eligible for download or skipping.
type PendingMediaItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Size   int64  `json:"size"`
	Reason string `json:"reason,omitempty"`
}

// PendingMediaReport returns both remaining downloadable media and permanently skipped items.
type PendingMediaReport struct {
	Slug    string              `json:"slug"`
	Pending []PendingMediaItem  `json:"pending"`
	Skipped []SkippedMediaEntry `json:"skipped"`
}

func (a *App) skippedMediaPath(slug string) string {
	return filepath.Join(a.workspaceDir(slug), skippedMediaFileName)
}

func (a *App) readSkippedMedia(slug string) []SkippedMediaEntry {
	if slug == "" {
		return nil
	}
	raw, err := os.ReadFile(a.skippedMediaPath(slug))
	if err != nil {
		return nil
	}
	var doc skippedMediaFile
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	out := make([]SkippedMediaEntry, 0, len(doc.Items))
	seen := make(map[string]bool, len(doc.Items))
	for _, item := range doc.Items {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		item.ID = id
		out = append(out, item)
	}
	return out
}

func (a *App) skippedMediaSet(slug string) map[string]bool {
	items := a.readSkippedMedia(slug)
	if len(items) == 0 {
		return nil
	}
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item.ID] = true
	}
	return set
}

func (a *App) writeSkippedMedia(slug string, items []SkippedMediaEntry) error {
	if err := a.guardWritable(); err != nil {
		return err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return err
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].SkippedAt != items[j].SkippedAt {
			return items[i].SkippedAt > items[j].SkippedAt
		}
		return items[i].ID < items[j].ID
	})
	doc := skippedMediaFile{Version: 1, Items: items}
	if doc.Items == nil {
		doc.Items = []SkippedMediaEntry{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(a.skippedMediaPath(slug), data, 0644)
}

func (f *Facade) taskReasonForSlug(slug, taskID string) string {
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	if taskID != "" {
		for _, t := range f.tasks {
			dto := t.snapshot()
			if dto.ID == taskID {
				return strings.TrimSpace(dto.Error)
			}
		}
	}
	for i := len(f.tasks) - 1; i >= 0; i-- {
		dto := f.tasks[i].snapshot()
		if dto.Slug == slug && strings.TrimSpace(dto.Error) != "" {
			return strings.TrimSpace(dto.Error)
		}
	}
	return ""
}

// PendingMediaList returns all non-skipped missing media items and the permanent skip list.
func (f *Facade) PendingMediaList(slug, taskID string) (PendingMediaReport, error) {
	if f.ManagedRemoteUnavailable() {
		f.TryResumeRemoteLibrary()
	}
	if f.ManagedRemoteUnavailable() {
		return PendingMediaReport{}, errors.New("远程档案库等待重连")
	}
	root := f.libraryRoot()
	if root == "" {
		return PendingMediaReport{}, errors.New("当前尚未选择档案库")
	}
	if _, err := checkedWorkspaceDir(root, slug); err != nil {
		return PendingMediaReport{}, err
	}
	a := &App{Settings: Settings{LibraryRoot: root}}
	skipped := a.readSkippedMedia(slug)
	skippedSet := make(map[string]bool, len(skipped))
	for _, item := range skipped {
		skippedSet[item.ID] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), plannedArchiveScanTimeout)
	defer cancel()
	plan, _, err := a.estimateMissingPlanProgress(ctx, slug, nil)
	if err != nil {
		return PendingMediaReport{}, err
	}
	reason := f.taskReasonForSlug(slug, taskID)
	pending := make([]PendingMediaItem, 0, len(plan.IDs))
	for id, size := range plan.IDs {
		if skippedSet[id] {
			continue
		}
		name := strings.TrimSpace(plan.Names[id])
		if name == "" {
			name = "消息 #" + id
		}
		kind := plan.Kinds[id]
		if kind == "" {
			kind = "file"
		}
		pending = append(pending, PendingMediaItem{
			ID:     id,
			Name:   name,
			Kind:   kind,
			Size:   size,
			Reason: reason,
		})
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Size != pending[j].Size {
			return pending[i].Size > pending[j].Size
		}
		return pending[i].ID < pending[j].ID
	})
	if skipped == nil {
		skipped = []SkippedMediaEntry{}
	}
	return PendingMediaReport{Slug: slug, Pending: pending, Skipped: skipped}, nil
}

// SkipMediaItems adds or updates entries in the chat's permanent skipped-media.json.
func (f *Facade) SkipMediaItems(slug string, entries []SkippedMediaEntry, taskID string) (PendingMediaReport, error) {
	if f.ManagedRemoteUnavailable() {
		f.TryResumeRemoteLibrary()
	}
	if f.ManagedRemoteUnavailable() {
		return PendingMediaReport{}, errors.New("远程档案库等待重连")
	}
	a, err := f.skippedMediaApp()
	if err != nil {
		return PendingMediaReport{}, err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return PendingMediaReport{}, err
	}
	skippedMediaMu.Lock()
	current := a.readSkippedMedia(slug)
	byID := make(map[string]SkippedMediaEntry, len(current)+len(entries))
	for _, item := range current {
		byID[item.ID] = item
	}
	now := time.Now().UnixMilli()
	for _, item := range entries {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		item.ID = id
		if item.SkippedAt == 0 {
			item.SkippedAt = now
		}
		byID[id] = item
	}
	merged := make([]SkippedMediaEntry, 0, len(byID))
	for _, item := range byID {
		merged = append(merged, item)
	}
	writeErr := a.writeSkippedMedia(slug, merged)
	skippedMediaMu.Unlock()
	if writeErr != nil {
		return PendingMediaReport{}, writeErr
	}
	return f.PendingMediaList(slug, taskID)
}

// RestoreSkippedMedia removes entries from skipped-media.json so future syncs include them again.
func (f *Facade) RestoreSkippedMedia(slug string, ids []string, taskID string) (PendingMediaReport, error) {
	if f.ManagedRemoteUnavailable() {
		f.TryResumeRemoteLibrary()
	}
	if f.ManagedRemoteUnavailable() {
		return PendingMediaReport{}, errors.New("远程档案库等待重连")
	}
	a, err := f.skippedMediaApp()
	if err != nil {
		return PendingMediaReport{}, err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return PendingMediaReport{}, err
	}
	remove := make(map[string]bool, len(ids))
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			remove[trimmed] = true
		}
	}
	skippedMediaMu.Lock()
	current := a.readSkippedMedia(slug)
	kept := slices.DeleteFunc(current, func(item SkippedMediaEntry) bool {
		return remove[item.ID]
	})
	writeErr := a.writeSkippedMedia(slug, kept)
	skippedMediaMu.Unlock()
	if writeErr != nil {
		return PendingMediaReport{}, writeErr
	}
	return f.PendingMediaList(slug, taskID)
}
