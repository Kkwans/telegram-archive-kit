package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	static "telegramarchivekit/assets"
	"telegramarchivekit/internal/platform"
	"telegramarchivekit/internal/render"
)

// builtinThemeVersion identifies the built-in Beautifier theme edition bundled
// with this build; it is recorded in each library's SOURCE.txt so diagnostics
// can spot a stale materialized theme from an older TAK build.
const builtinThemeVersion = "3"

func (a *App) beautifierDir() string {
	return filepath.Join(a.Settings.LibraryRoot, "assets", "beautifier")
}
func (a *App) beautifierStyle() string  { return filepath.Join(a.beautifierDir(), "style.css") }
func (a *App) beautifierScript() string { return filepath.Join(a.beautifierDir(), "script.js") }

func (a *App) beautifierAssetStatus() (exact bool, source string) {
	b, _ := os.ReadFile(filepath.Join(a.beautifierDir(), "SOURCE.txt"))
	source = strings.TrimSpace(string(b))
	exact = strings.Contains(source, "TelegramArchiveKit built-in theme") &&
		strings.Contains(source, "themeVersion="+builtinThemeVersion) &&
		fileSizeAtLeast(a.beautifierStyle(), 50_000) && fileSizeAtLeast(a.beautifierScript(), 50_000)
	if source == "" {
		source = "未记录"
	}
	return exact, source
}

func fileSizeAtLeast(path string, n int64) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() >= n
}

// ensureBeautifierAssets materializes the built-in Beautifier theme into the
// library. The theme is the complete Kkwans/telegram-export-beautifier edition
// (upstream commit 608ac73) bundled with the binary: fully offline, no runtime
// downloads. Files are always rewritten so a theme shipped in a newer TAK build
// replaces whatever an older build left behind.
func (a *App) ensureBeautifierAssets(progress func(string)) error {
	if progress != nil {
		progress("正在写入内置 Beautifier 主题")
	}
	if err := os.MkdirAll(a.beautifierDir(), 0755); err != nil {
		return err
	}
	css, err := static.BeautifierTheme.ReadFile("ui/beautifier-theme.css")
	if err != nil {
		return err
	}
	js, err := static.BeautifierTheme.ReadFile("ui/beautifier-theme.js")
	if err != nil {
		return err
	}
	if err := platform.AtomicWriteFile(a.beautifierStyle(), css, 0644); err != nil {
		return err
	}
	if err := platform.AtomicWriteFile(a.beautifierScript(), js, 0644); err != nil {
		return err
	}
	source := "TelegramArchiveKit built-in theme\nedition=full (Kkwans/telegram-export-beautifier 608ac73a4b4cf6a02811d28d224f1285d90ba03d)\nthemeVersion=" + builtinThemeVersion + "\n"
	return os.WriteFile(filepath.Join(a.beautifierDir(), "SOURCE.txt"), []byte(source), 0644)
}

func (a *App) buildBeautifierPages(slug string, arc *Archive) error {
	return a.buildBeautifierPagesContext(context.Background(), slug, arc)
}

func (a *App) buildBeautifierPagesContext(ctx context.Context, slug string, arc *Archive) error {
	if arc == nil {
		return fmt.Errorf("archive is nil")
	}
	if err := a.ensureBeautifierAssets(nil); err != nil {
		return err
	}
	return a.renderWorkspacePagesContext(ctx, slug, arc)
}

func (a *App) renderWorkspacePages(slug string, arc *Archive) error {
	return a.renderWorkspacePagesContext(context.Background(), slug, arc)
}

var generatedPageName = regexp.MustCompile(`^(strict-)?messages[0-9]*\.html$`)
var messagePageLink = regexp.MustCompile(`href="messages(\d*)\.html`)

func (a *App) renderWorkspacePagesContext(ctx context.Context, slug string, arc *Archive) error {
	ws := a.workspaceDir(slug)
	pages := render.VisualPages(arc.Messages)
	totalPages := len(pages)
	written := make(map[string]bool, 2*totalPages)
	offset := 0
	for page, msgs := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := "messages.html"
		if page > 0 {
			name = fmt.Sprintf("messages%d.html", page+1)
		}
		content := render.RenderPage(arc.Chat, msgs, page+1, totalPages)
		if err := platform.AtomicWriteFile(filepath.Join(ws, name), []byte(content), 0644); err != nil {
			return err
		}
		// Keep the same page boundaries as the default inferred view, so
		// search IDs and global date links resolve to the same page number.
		// Only the true Telegram grouped_id is allowed in the strict view.
		// VisualPages groups consecutive messages without reordering them.
		start := offset
		for _, visual := range msgs {
			offset += len(visual.SourceIDs)
		}
		strict := render.GroupStrictAlbums(arc.Messages[start:offset])
		strictHTML := render.RenderPage(arc.Chat, strict, page+1, totalPages)
		// The strict pages are siblings of default pages; preserve all asset
		// relative paths and rewrite only HTML page navigation links.
		strictHTML = messagePageLink.ReplaceAllString(strictHTML, `href="strict-messages${1}.html`)
		strictName := "strict-" + name
		if err := platform.AtomicWriteFile(filepath.Join(ws, strictName), []byte(strictHTML), 0644); err != nil {
			return err
		}
		written[name], written[strictName] = true, true
	}
	// Only retire obsolete generated pages once both views have been written.
	entries, err := os.ReadDir(ws)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if !entry.IsDir() && !written[name] && generatedPageName.MatchString(name) {
			if err := os.Remove(filepath.Join(ws, entry.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

const archiveDataScriptPrefix = "window.__TAK_CHAT_DATA__ = "

// readBuiltArchive loads the data already serialized for the viewer. Refreshing
// UI therefore never reads result.json, scans media or recomputes completeness.
func (a *App) readBuiltArchive(slug string) (*Archive, error) {
	b, err := os.ReadFile(filepath.Join(a.dataDir(slug), "archive-data.js"))
	if err != nil {
		return nil, fmt.Errorf("找不到已归档数据：%w", err)
	}
	return decodeBuiltArchive(b)
}

func decodeBuiltArchive(b []byte) (*Archive, error) {
	s := strings.TrimSpace(string(b))
	if !strings.HasPrefix(s, archiveDataScriptPrefix) {
		return nil, fmt.Errorf("已归档数据格式无法识别")
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, archiveDataScriptPrefix))
	s = strings.TrimSuffix(s, ";")
	var arc Archive
	if err := json.Unmarshal([]byte(s), &arc); err != nil {
		return nil, fmt.Errorf("已归档数据解析失败：%w", err)
	}
	return &arc, nil
}

func (a *App) refreshWorkspaceWeb(slug string) error {
	arc, err := a.readBuiltArchive(slug)
	if err != nil {
		return err
	}
	if err := a.renderWorkspacePages(slug, arc); err != nil {
		return err
	}
	if err := a.writeSearchIndex(slug, arc); err != nil {
		return err
	}
	if err := a.writeDateIndex(slug, arc); err != nil {
		return err
	}
	return a.writeMediaIndex(slug, arc)
}

func (a *App) firstMessagePage(slug string) string {
	return filepath.Join(a.workspaceDir(slug), "messages.html")
}
func (a *App) writeSearchIndex(slug string, arc *Archive) error {
	if arc == nil {
		return nil
	}
	out, err := SearchIndexScript(arc)
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(filepath.Join(a.dataDir(slug), "search-index.js"), out, 0644)
}

// SearchIndexScript is shared by the offline builder and the web deployment.
func SearchIndexScript(arc *Archive) ([]byte, error) {
	type srow struct {
		ID, From, Text string
		TS             int64
		Page           int
		Media          []string
		Preview        string `json:"Preview,omitempty"`
		PreviewKind    string `json:"PreviewKind,omitempty"`
		MediaSource    string `json:"MediaSource,omitempty"`
	}
	rows := make([]srow, 0, len(arc.Messages))
	pageOf := render.VisualPageIDs(arc.Messages)
	for _, m := range arc.Messages {
		r := srow{ID: m.ID, From: m.From, Text: render.CompactWhitespace(m.Text), TS: m.TS, Page: pageOf[m.ID]}
		for _, x := range m.Media {
			r.Media = append(r.Media, x.Name)
			if r.PreviewKind == "" && (x.Kind == "image" || x.Kind == "video") {
				r.PreviewKind = x.Kind
				r.MediaSource = filepath.ToSlash(x.Path)
				r.Preview = filepath.ToSlash(x.Thumb)
				if r.Preview == "" && x.Kind == "image" {
					r.Preview = filepath.ToSlash(x.Path)
				}
			}
		}
		rows = append(rows, r)
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	out := append([]byte("window.__TAK_SEARCH__ = "), b...)
	out = append(out, []byte(";\n")...)
	return out, nil
}

// Cross-page date navigation index, restricted to real visible messages.
func (a *App) writeDateIndex(slug string, arc *Archive) error {
	out, err := DateIndexScript(arc)
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(filepath.Join(a.dataDir(slug), "date-index.js"), out, 0644)
}

// DateIndexScript preserves the same page and anchor semantics on both sites.
func DateIndexScript(arc *Archive) ([]byte, error) {
	type dateRow struct {
		Date    string `json:"date"`
		Page    int    `json:"page"`
		ID      string `json:"id"`
		Count   int    `json:"count"`
		Preview string `json:"preview,omitempty"`
	}
	result := []dateRow{}
	positions := map[string]int{}
	pageOf := render.VisualPageIDs(arc.Messages)
	for _, m := range arc.Messages {
		if m.Type == "service" {
			continue
		}
		if m.TS == 0 {
			continue
		}
		d := time.Unix(m.TS, 0).Local().Format("2006-01-02")
		if k, ok := positions[d]; ok {
			result[k].Count++
			if result[k].Preview == "" && len(m.Media) > 0 {
				for _, media := range m.Media {
					if media.Kind == "image" || media.Kind == "video" {
						result[k].Preview = media.Thumb
						if result[k].Preview == "" && media.Kind == "image" {
							result[k].Preview = media.Path
						}
						break
					}
				}
			}
			continue
		}
		r := dateRow{Date: d, Page: pageOf[m.ID], ID: m.ID, Count: 1}
		for _, media := range m.Media {
			if media.Kind == "image" || media.Kind == "video" {
				r.Preview = media.Thumb
				if r.Preview == "" && media.Kind == "image" {
					r.Preview = media.Path
				}
				break
			}
		}
		positions[d] = len(result)
		result = append(result, r)
	}
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return append(append([]byte("window.__TAK_DATES__ = "), b...), []byte(";\n")...), nil
}

func (a *App) writeMediaIndex(slug string, arc *Archive) error {
	out, err := MediaIndexScript(arc)
	if err != nil {
		return err
	}
	if err := platform.AtomicWriteFile(filepath.Join(a.dataDir(slug), "media-index.js"), out, 0644); err != nil {
		return err
	}
	cover, err := ReaderCoverScript(arc)
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(filepath.Join(a.dataDir(slug), "reader-cover.js"), cover, 0644)
}

// ReaderCoverScript avoids loading every chat's full media index on the
// library screen. The publication server passes an already scoped archive
// whose media URLs have been replaced by opaque handles.
func ReaderCoverScript(arc *Archive) ([]byte, error) {
	var path *string
	for i := len(arc.Messages) - 1; i >= 0 && path == nil; i-- {
		for _, item := range arc.Messages[i].Media {
			if item.Path == "" || (item.Kind != "image" && item.Kind != "video") {
				continue
			}
			preview := item.Thumb
			if preview == "" && item.Kind == "image" && item.Size > 0 && item.Size <= 2<<20 {
				preview = item.Path
			}
			if preview != "" {
				path = &preview
				break
			}
		}
	}
	b, err := json.Marshal(path)
	if err != nil {
		return nil, err
	}
	return append(append([]byte("window.__TAK_READER_COVER__ = "), b...), ';', '\n'), nil
}

// MediaIndexScript exports a compact flat media list (with message timestamp,
// visual page number, size, and duration) for both offline archives and live
// web publication media gallery modals.
func MediaIndexScript(arc *Archive) ([]byte, error) {
	type webMediaRow struct {
		ID       string `json:"id"`
		TS       int64  `json:"ts,omitempty"`
		Page     int    `json:"page"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Path     string `json:"path"`
		Thumb    string `json:"thumb,omitempty"`
		Size     int64  `json:"size,omitempty"`
		Duration int    `json:"dur,omitempty"`
		Caption  string `json:"caption"` // An explicit empty string distinguishes this index from older ones.
		Album    string `json:"album,omitempty"`
		Author   string `json:"author,omitempty"`
	}
	// Only an explicit Telegram album with a single caption can lend it to
	// another item. Keep original message IDs, even for visually grouped media.
	captions := make(map[string]*Message)
	for i := range arc.Messages {
		m := &arc.Messages[i]
		if m.Type == "service" || m.GroupedID == "" || m.GroupedID == "0" || strings.TrimSpace(m.Text) == "" {
			continue
		}
		if _, seen := captions[m.GroupedID]; seen {
			captions[m.GroupedID] = nil
		} else {
			captions[m.GroupedID] = m
		}
	}
	pageOf := render.VisualPageIDs(arc.Messages)
	rows := make([]webMediaRow, 0, arc.Stats.MediaFiles)
	for _, m := range arc.Messages {
		if m.Type == "service" || len(m.Media) == 0 {
			continue
		}
		pg := pageOf[m.ID]
		if pg < 1 {
			pg = 1
		}
		album := m.GroupedID
		if album == "0" {
			album = ""
		}
		caption := m.Text
		if strings.TrimSpace(caption) == "" {
			caption = ""
			if source := captions[album]; source != nil && source.From == m.From && source.FromID == m.FromID &&
				(source.TS == 0 || m.TS == 0 || render.Abs64(source.TS-m.TS) <= 600) {
				caption = source.Text
			}
		}
		for _, item := range m.Media {
			if item.Path == "" {
				continue
			}
			kind := strings.ToLower(item.Kind)
			switch kind {
			case "image", "video", "audio", "file":
			default:
				kind = "file"
			}
			rows = append(rows, webMediaRow{
				ID:       m.ID,
				TS:       m.TS,
				Page:     pg,
				Kind:     kind,
				Name:     item.Name,
				Path:     item.Path,
				Thumb:    item.Thumb,
				Size:     item.Size,
				Duration: item.Duration,
				Caption:  caption,
				Album:    album,
				Author:   m.From,
			})
		}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return append(append([]byte("window.__TAK_MEDIA__ = "), b...), []byte(";\n")...), nil
}
