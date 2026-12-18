package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"telegramarchivekit/internal/archive"
	"telegramarchivekit/internal/media"
	"telegramarchivekit/internal/platform"
)

type officialIndexedExport struct {
	Meta  OfficialExportMeta `json:"meta"`
	Media map[string][]Media `json:"media"`
}

type officialIndexFile struct {
	Version   int                     `json:"version"`
	UpdatedAt string                  `json:"updated_at"`
	Exports   []officialIndexedExport `json:"exports"`
}

// officialIndexVersion 3 reuses Telegram's exported `*_thumb.jpg` siblings so
// imported chats show covers without waiting for FFmpeg.
const officialIndexVersion = 3

func uniqueOfficialWorkspace(workspaces []WorkspaceMeta, name string) string {
	var slug string
	for _, m := range workspaces {
		if strings.EqualFold(strings.TrimSpace(m.Chat.Name), strings.TrimSpace(name)) {
			if slug != "" {
				return ""
			}
			slug = m.Slug
		}
	}
	return slug
}

func (a *App) officialIndexPath(slug string) string {
	return filepath.Join(a.workspaceDir(slug), "official-media-index.json")
}

func (a *App) loadOfficialIndex(slug string) (officialIndexFile, error) {
	var idx officialIndexFile
	b, err := os.ReadFile(a.officialIndexPath(slug))
	if err != nil {
		if os.IsNotExist(err) {
			return idx, nil
		}
		return idx, err
	}
	err = json.Unmarshal(b, &idx)
	return idx, err
}

func (a *App) saveOfficialIndex(slug string, idx officialIndexFile) error {
	idx.Version = officialIndexVersion
	idx.UpdatedAt = time.Now().Format(time.RFC3339)
	return writeJSON(a.officialIndexPath(slug), idx)
}

// refreshOfficialIndex re-analyses every recorded export in memory. Exports whose folder is gone are kept
// untouched rather than dropped, because the archive still references them.
func (a *App) refreshOfficialIndex(slug string, idx officialIndexFile) officialIndexFile {
	ws := a.workspaceDir(slug)
	for i := range idx.Exports {
		root := idx.Exports[i].Meta.Root
		candidates := []string{root, filepath.Join(ws, filepath.FromSlash(root))}
		found := ""
		for _, c := range candidates {
			if st, err := os.Stat(c); err == nil && st.IsDir() {
				found = c
				break
			}
		}
		if found == "" {
			continue
		}
		meta, media, err := archive.AnalyzeOfficialExport(found, ws, idx.Exports[i].Meta.Mode)
		if err != nil || len(media) == 0 {
			continue
		}
		if meta.Name == "" {
			meta.Name = idx.Exports[i].Meta.Name
		}
		idx.Exports[i] = officialIndexedExport{Meta: meta, Media: media}
	}
	return idx
}

func (a *App) officialMediaByID(slug string, persistRefresh bool) map[string][]Media {
	files, _ := a.checkedOfficialMedia(context.Background(), slug, persistRefresh)
	return files
}

func (a *App) checkedOfficialMedia(ctx context.Context, slug string, persistRefresh bool) (map[string][]Media, error) {
	idx, err := a.loadOfficialIndex(slug)
	if err != nil || len(idx.Exports) == 0 {
		return nil, err
	}
	if idx.Version < officialIndexVersion {
		idx = a.refreshOfficialIndex(slug, idx)
		if persistRefresh {
			if err := a.saveOfficialIndex(slug, idx); err != nil {
				return nil, err
			}
		}
	}
	// The index records the paths at import time. Read each parent directory
	// once so a remote export does not require a separate stat per attachment.
	ws := a.workspaceDir(slug)
	dirs := map[string]map[string]int64{}
	sizeOf := func(path string) (int64, error) {
		abs := media.MediaLocalPath(ws, path)
		dir, name := filepath.Dir(abs), filepath.Base(abs)
		sizes, ok := dirs[dir]
		if !ok {
			entries, err := readDirContext(ctx, dir)
			if err != nil && !os.IsNotExist(err) {
				return 0, err
			}
			sizes = make(map[string]int64, len(entries))
			for _, entry := range entries {
				if !entry.Type().IsRegular() {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					return 0, err
				}
				sizes[catalogRelKey(entry.Name())] = info.Size()
			}
			dirs[dir] = sizes
		}
		return sizes[catalogRelKey(name)], nil
	}
	out := map[string][]Media{}
	for _, ex := range idx.Exports {
		for id, files := range ex.Media {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for _, file := range files {
				if file.Path == "" {
					continue
				}
				size, err := sizeOf(file.Path)
				if err != nil {
					return nil, fmt.Errorf("读取官方导出媒体失败：%w", err)
				}
				if size == 0 {
					continue
				}
				file.Size = size
				if file.Thumb != "" {
					if size, err := sizeOf(file.Thumb); err != nil || size == 0 {
						file.Thumb = ""
					}
				}
				out[id] = append(out[id], file)
			}
			out[id] = archive.DedupeMedia(out[id])
		}
	}
	return out, nil
}

func (a *App) registerOfficialExport(slug, root, mode string) (OfficialExportMeta, error) {
	meta, media, err := archive.AnalyzeOfficialExport(root, a.workspaceDir(slug), mode)
	if err != nil {
		return OfficialExportMeta{}, err
	}
	idx, err := a.loadOfficialIndex(slug)
	if err != nil {
		return OfficialExportMeta{}, err
	}
	wm, err := a.readWorkspaceMeta(slug)
	if err != nil {
		return OfficialExportMeta{}, err
	}
	// Replace an existing record pointing to the same root, otherwise append.
	replaced := false
	for i := range idx.Exports {
		if strings.EqualFold(filepath.Clean(idx.Exports[i].Meta.Root), filepath.Clean(meta.Root)) {
			idx.Exports[i] = officialIndexedExport{Meta: meta, Media: media}
			replaced = true
			break
		}
	}
	if !replaced {
		idx.Exports = append(idx.Exports, officialIndexedExport{Meta: meta, Media: media})
	}
	if err := a.saveOfficialIndex(slug, idx); err != nil {
		return OfficialExportMeta{}, err
	}
	wm.OfficialExports = nil
	for _, x := range idx.Exports {
		wm.OfficialExports = append(wm.OfficialExports, x.Meta)
	}
	if wm.Slug == "" {
		wm.Slug = slug
	}
	if wm.Chat.Name == "" {
		wm.Chat.Name = meta.Name
	}
	wm.UpdatedAt = time.Now()
	if err := a.writeWorkspaceMeta(slug, wm); err != nil {
		return OfficialExportMeta{}, err
	}
	return meta, nil
}

// officialRoots resolves every recorded export folder that still exists. Roots
// are stored relative to the workspace for managed/copied imports.
func (a *App) officialRoots(slug string) []string {
	idx, err := a.loadOfficialIndex(slug)
	if err != nil || len(idx.Exports) == 0 {
		return nil
	}
	ws := a.workspaceDir(slug)
	var roots []string
	for _, ex := range idx.Exports {
		root := filepath.FromSlash(ex.Meta.Root)
		candidates := []string{root}
		if !filepath.IsAbs(root) {
			candidates = []string{filepath.Join(ws, root), root}
		}
		for _, c := range candidates {
			if st, er := os.Stat(c); er == nil && st.IsDir() {
				roots = append(roots, c)
				break
			}
		}
	}
	return roots
}

func (a *App) hasOfficialExport(slug string) bool {
	return len(a.officialRoots(slug)) > 0
}

// buildOfficialArchive parses messages.html pages directly, so an official-only
// workspace can produce thumbnails and archive pages without result.json.
func (a *App) buildOfficialArchive(slug string, persistRefresh bool) (*Archive, error) {
	roots := a.officialRoots(slug)
	if len(roots) == 0 {
		return nil, errors.New("找不到官方 ChatExport 目录")
	}
	meta, err := a.readWorkspaceMeta(slug)
	if err != nil {
		return nil, err
	}
	if len(roots) < len(meta.OfficialExports) {
		return nil, errors.New("部分官方 ChatExport 目录不可访问，已停止生成聊天源数据")
	}
	files, err := a.checkedOfficialMedia(context.Background(), slug, persistRefresh)
	if err != nil {
		return nil, err
	}
	arc, err := archive.BuildOfficialArchive(roots, files, meta.Chat.Name)
	if err != nil {
		return nil, err
	}
	arc.Chat.ID = meta.Chat.ID
	if arc.Chat.Type == "" {
		arc.Chat.Type = meta.Chat.Type
	}
	return arc, nil
}

// persistOfficialSource writes a normalized result.json for an official-only
// workspace. Online updates then know the highest local message id and can
// fetch only genuinely new messages instead of re-counting the whole history.
func (a *App) persistOfficialSource(slug string, arc *Archive) error {
	path := a.sourcePath(slug)
	if sourceFileReady(path) {
		return nil
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Size() != 0 {
			return errors.New("已有 result.json 无法识别，已保留原文件，请核对聊天源数据")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	root := officialResultRoot(arc)
	b, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return platform.AtomicWriteFile(path, b, 0644)
}

func officialResultRoot(arc *Archive) map[string]any {
	root := map[string]any{
		"name":     arc.Chat.Name,
		"type":     fallback(arc.Chat.Type, "official"),
		"messages": []any{},
	}
	if arc.Chat.ID != "" {
		root["id"] = arc.Chat.ID
	}
	arr := make([]any, 0, len(arc.Messages))
	for _, m := range arc.Messages {
		var id any = m.ID
		if n, err := strconv.ParseInt(m.ID, 10, 64); err == nil {
			id = n
		}
		date := m.Date
		if date == "" && m.TS > 0 {
			date = time.Unix(m.TS, 0).Local().Format("2006-01-02 15:04:05")
		}
		item := map[string]any{
			"id":            id,
			"type":          fallback(m.Type, "message"),
			"date":          date,
			"date_unixtime": strconv.FormatInt(m.TS, 10),
			"from":          m.From,
			"text":          m.Text,
		}
		if len(m.Media) > 0 {
			first := m.Media[0]
			switch first.Kind {
			case "image":
				item["media_type"] = "photo"
				item["photo"] = first.Name
			case "video":
				item["media_type"] = "video_file"
				item["file"] = first.Name
			case "audio":
				item["media_type"] = "audio_file"
				item["file"] = first.Name
			default:
				item["media_type"] = "document"
				item["file"] = first.Name
			}
			item["file_size"] = first.Size
		}
		arr = append(arr, item)
	}
	root["messages"] = arr
	return root
}

func (a *App) ensureOfficialSource(slug string) (bool, error) {
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return false, err
	}
	if sourceFileReady(a.sourcePath(slug)) || !a.hasOfficialExport(slug) {
		return false, nil
	}
	if err := a.guardWritable(); err != nil {
		return false, err
	}
	arc, err := a.buildOfficialArchive(slug, true)
	if err != nil {
		return false, err
	}
	if err := a.persistOfficialSource(slug, arc); err != nil {
		return false, err
	}
	if err := a.buildLibrary(); err != nil {
		return true, err
	}
	return true, nil
}

func (a *App) managedOfficialRoot(slug, sourceName string) string {
	name := sanitizePathComponent(sourceName)
	if name == "" {
		name = "TelegramExport"
	}
	return filepath.Join(a.workspaceDir(slug), "official_exports", name)
}

func (a *App) primaryOfficialMessagesRel(slug string) string {
	idx, err := a.loadOfficialIndex(slug)
	if err != nil || len(idx.Exports) == 0 {
		return ""
	}
	ex := idx.Exports[0].Meta
	if ex.Mode == "referenced" {
		return archive.PathToFileURL(filepath.Join(ex.Root, "messages.html"))
	}
	// Root is stored relative to the workspace for managed/copied imports.
	root := filepath.FromSlash(ex.Root)
	if filepath.IsAbs(root) {
		rel, er := filepath.Rel(a.Settings.LibraryRoot, filepath.Join(root, "messages.html"))
		if er == nil {
			return filepath.ToSlash(rel)
		}
		return archive.PathToFileURL(filepath.Join(root, "messages.html"))
	}
	return filepath.ToSlash(filepath.Join("chats", slug, root, "messages.html"))
}
