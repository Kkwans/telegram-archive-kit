package app

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrNativeDownloadFallback signals that the native gotd downloader cannot
// handle a particular chat (for example, an imported official ChatExport that
// lacks a Telegram numeric ID or is not accessible in the current session) and
// the caller should fall back transparently to external tdl.exe.
var ErrNativeDownloadFallback = errors.New("native download fallback to tdl")

type NativeDownloadItem struct {
	MsgID        int
	ExpectedSize int64
	FileName     string
	Kind         string // image | video | audio | file
}

type NativeDownloadProgress struct {
	State      string
	Detail     string
	DoneDelta  int
	BytesDelta int64
	SpeedNow   float64
	Active     []TaskProgress
	Completed  []TaskProgress
}

type NativeDownloadRequest struct {
	LibraryRoot   string
	Slug          string
	ChatID        int64
	ChatType      string
	ChatName      string
	Namespace     string
	Proxy         string
	MediaDir      string
	Pass          int
	Concurrent    int
	Threads       int
	StallSec      int
	MaxRetries    int
	Items         []NativeDownloadItem
	BaselineDone  int
	BaselineBytes int64
	TotalFiles    int
	TotalBytes    int64
	KnownCount    int
	KnownBytes    int64
	Report        func(NativeDownloadProgress)
}

type NativeDownloaderFunc func(ctx context.Context, req NativeDownloadRequest) error

func (a *App) runNativeDownload(
	ctx context.Context,
	slug, chatName string,
	meta WorkspaceMeta,
	pass int,
	basePlan, pendingPlan downloadPlan,
	ui downloadUI,
) error {
	if a.nativeDownloader == nil {
		return ErrNativeDownloadFallback
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(meta.Chat.ID), 10, 64)
	if err != nil || chatID == 0 {
		return ErrNativeDownloadFallback
	}
	items := make([]NativeDownloadItem, 0, len(pendingPlan.IDs))
	for idStr, sz := range pendingPlan.IDs {
		mid, perr := strconv.Atoi(strings.TrimSpace(idStr))
		if perr != nil || mid <= 0 {
			continue
		}
		items = append(items, NativeDownloadItem{
			MsgID:        mid,
			ExpectedSize: sz,
			FileName:     pendingPlan.Names[idStr],
			Kind:         pendingPlan.Kinds[idStr],
		})
	}
	if len(items) == 0 {
		return nil
	}
	sort.Slice(items, func(i, j int) bool { return items[i].MsgID < items[j].MsgID })

	baselineDone, baselineBytes := a.downloadProgressState(slug, basePlan, nil)
	started := time.Now()
	totalBytes, _ := estimatedTotalBytes(basePlan)

	req := NativeDownloadRequest{
		LibraryRoot:   a.Settings.LibraryRoot,
		Slug:          slug,
		ChatID:        chatID,
		ChatType:      meta.Chat.Type,
		ChatName:      chatName,
		Namespace:     a.Settings.TdlNamespace,
		Proxy:         a.effectiveProxy(),
		MediaDir:      a.mediaDir(slug),
		Pass:          pass,
		Concurrent:    max(1, a.Settings.Concurrent),
		Threads:       max(1, a.Settings.Threads),
		StallSec:      max(30, a.Settings.StallTimeoutSeconds),
		MaxRetries:    max(1, a.Settings.StalledFileRetries),
		Items:         items,
		BaselineDone:  baselineDone,
		BaselineBytes: baselineBytes,
		TotalFiles:    basePlan.Total,
		TotalBytes:    totalBytes,
		KnownCount:    basePlan.KnownCount,
		KnownBytes:    basePlan.KnownBytes,
		Report: func(p NativeDownloadProgress) {
			if ui == nil {
				return
			}
			done := baselineDone + p.DoneDelta
			if done > basePlan.Total && basePlan.Total > 0 {
				done = basePlan.Total
			}
			totalB := baselineBytes + p.BytesDelta
			state := p.State
			if state == "" {
				state = "正在下载"
			}
			snap := newDownloadSnapshotFull(
				chatName,
				pass,
				basePlan,
				done,
				totalB,
				p.SpeedNow,
				time.Since(started),
				state,
				p.Detail,
				0,
				max(1, a.Settings.Concurrent),
				max(1, a.Settings.Threads),
				nil,
				nil,
				p.Active,
				p.Completed,
			)
			ui.Render(snap)
		},
	}

	err = a.nativeDownloader(ctx, req)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, errUserAbort) {
		return errUserAbort
	}
	return err
}
