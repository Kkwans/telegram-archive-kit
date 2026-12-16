package app

import (
	"context"
	"fmt"
)

// Finalization runs inside the owning worker, before it publishes the terminal
// state. Stopping a transfer must not cancel indexing files already on disk.
func (f *Facade) finalizeDownload(a *App, slug string, task *backgroundTask, opID string) (*Archive, error) {
	parent := f.webLifetime
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	task.setPhase("building", 100, "正在更新网页与媒体索引…")
	f.rebuildMu.Lock()
	defer f.rebuildMu.Unlock()
	ctx, cancel := context.WithTimeout(parent, plannedArchiveBuildTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.invalidateWorkspaceMedia(a.Settings.LibraryRoot, slug)
	progress := func(p OperationProgress) {
		if opID != "" {
			f.send("tak:operation", OperationDTO{OpID: opID, Phase: "build", Stage: p.Stage,
				Detail: p.Detail, Current: p.Current, Total: p.Total, Unit: p.Unit})
		}
		task.setPhase("building", 100, p.Stage+" · "+p.Detail)
	}
	var arc *Archive
	_, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug)
	if err == nil {
		arc, err = a.buildWorkspaceModeWithProgressCtx(ctx, slug, true, progress)
	}
	warning := ""
	if err != nil {
		err = fmt.Errorf("更新聊天网页失败：%w", plannedArchiveTimeoutError(err))
		warning = err.Error()
	} else if arc != nil && a.Settings.GenerateThumbnails {
		if missing := arc.Stats.MissingImagePreviews + arc.Stats.MissingVideoPreviews; missing > 0 {
			warning = fmt.Sprintf("网页已更新，仍有 %d 个封面未生成，可稍后重建网页补齐", missing)
		}
	}
	task.mu.Lock()
	task.dto.WebWarning = warning
	task.mu.Unlock()
	return arc, err
}
