package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"telegramarchivekit/internal/model"
)

type Entity = model.Entity
type Reaction = model.Reaction
type Media = model.Media
type Message = model.Message
type Chat = model.Chat
type Stats = model.Stats
type Archive = model.Archive
type Report = model.Report
type RawExport = model.RawExport
type OfficialExportMeta = model.OfficialExportMeta

func BuildArchive(jsonPath, mediaDir string) (*Archive, error) {
	return BuildArchiveWithExtra(jsonPath, mediaDir, nil)
}

func BuildArchiveWithExtra(jsonPath, mediaDir string, extra map[string][]Media) (*Archive, error) {
	return BuildArchiveWithDirs(jsonPath, []string{mediaDir}, extra)
}

// BuildArchiveWithDirs resolves media from several folders. TAK keeps photos,
// videos and audio in media/ but relocates documents to files/, so a build has
// to look in both without downloading anything twice.
func BuildArchiveWithDirsContext(ctx context.Context, jsonPath string, mediaDirs []string, extra map[string][]Media) (*Archive, error) {
	raw, err := ReadRawExportContext(ctx, jsonPath)
	if err != nil {
		return nil, err
	}
	return BuildArchiveFromExportContext(ctx, raw, mediaDirs, extra)
}

func BuildArchiveWithDirs(jsonPath string, mediaDirs []string, extra map[string][]Media) (*Archive, error) {
	return BuildArchiveWithDirsContext(context.Background(), jsonPath, mediaDirs, extra)
}

func ReadRawExportContext(ctx context.Context, jsonPath string) (RawExport, error) {
	type result struct {
		raw RawExport
		err error
	}
	done := make(chan result, 1)
	go func() {
		raw, err := ReadRawExport(jsonPath)
		done <- result{raw: raw, err: err}
	}()
	select {
	case <-ctx.Done():
		return RawExport{}, ctx.Err()
	case r := <-done:
		return r.raw, r.err
	}
}

func ReadRawExport(jsonPath string) (RawExport, error) {
	file, err := os.Open(jsonPath)
	if err != nil {
		return RawExport{}, fmt.Errorf("读取 result.json 失败: %w", err)
	}
	defer file.Close()
	var raw RawExport
	dec := json.NewDecoder(file)
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return RawExport{}, fmt.Errorf("解析 result.json 失败: %w", err)
	}
	return raw, nil
}

func BuildArchiveFromExport(raw RawExport, mediaDirs []string, extra map[string][]Media) (*Archive, error) {
	return BuildArchiveFromExportContext(context.Background(), raw, mediaDirs, extra)
}

func BuildArchiveFromExportContext(ctx context.Context, raw RawExport, mediaDirs []string, extra map[string][]Media) (*Archive, error) {
	return BuildArchiveFromExportProgress(ctx, raw, mediaDirs, extra, nil)
}

// BuildArchiveFromExportProgress reports reconciled source messages. Directory
// enumeration precedes this pass and has no reliable item count of its own.
func BuildArchiveFromExportProgress(ctx context.Context, raw RawExport, mediaDirs []string, extra map[string][]Media, progress func(int, int)) (*Archive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(raw.Messages) == 0 {
		return nil, errors.New("result.json 中没有 messages；请导出单个聊天，而不是完整账号数据")
	}

	mediaByID := map[string][]Media{}
	var unmatched []string
	for _, dir := range mediaDirs {
		by, um, err := ScanMediaContext(ctx, dir)
		if err != nil {
			return nil, err
		}
		for id, list := range by {
			mediaByID[id] = append(mediaByID[id], list...)
		}
		unmatched = append(unmatched, um...)
	}
	for id := range mediaByID {
		mediaByID[id] = DedupeMedia(mediaByID[id])
	}
	for id, files := range extra {
		filtered := make([]Media, 0, len(files))
		for _, file := range files {
			if IsThumbnailFile(file.Name) || IsThumbnailFile(file.Path) {
				continue
			}
			filtered = append(filtered, file)
		}
		mediaByID[id] = DedupeMedia(append(mediaByID[id], filtered...))
	}
	arc := &Archive{
		SchemaVersion: model.SchemaVersion,
		Generator:     "TelegramArchiveKit/" + model.Version,
		GeneratedAt:   time.Now().Format(time.RFC3339),
		Chat:          Chat{Name: raw.Name, Type: raw.Type, ID: AnyString(raw.ID)},
		Messages:      make([]Message, 0, len(raw.Messages)),
	}
	if strings.TrimSpace(arc.Chat.Name) == "" {
		arc.Chat.Name = "Telegram Archive"
	}

	used := map[string]bool{}
	stride := max(1, len(raw.Messages)/200)
	for index, rm := range raw.Messages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := normalizeMessage(rm)
		rawDuration := int(AnyInt64(rm["duration_seconds"]))
		if files := mediaByID[m.ID]; len(files) > 0 {
			if rawDuration > 0 {
				cloned := make([]Media, len(files))
				copy(cloned, files)
				for i := range cloned {
					if cloned[i].Duration == 0 && (cloned[i].Kind == "video" || cloned[i].Kind == "audio") {
						cloned[i].Duration = rawDuration
					}
				}
				files = cloned
			}
			m.Media = files
			for _, x := range files {
				used[x.Path] = true
			}
		}
		if m.ExpectedMedia {
			arc.Stats.ExpectedMedia++
		}
		missing := m.ExpectedMedia && len(m.Media) == 0
		if m.ExpectedMedia && m.ExpectedSize > 0 && len(m.Media) > 0 {
			matchedSize := false
			validImages := true
			for _, x := range m.Media {
				if x.Size == m.ExpectedSize {
					matchedSize = true
				}
				if x.Size <= 0 || (x.Kind != "image" && x.Kind != "gif") {
					validImages = false
				}
			}
			// Telegram's photo file_size describes the original upload while
			// tdl may save a valid recompressed size. A present image is not a
			// missing media just because those sizes differ.
			if !matchedSize && !validImages {
				missing = true
				arc.Stats.SizeMismatch++
			}
		}
		if missing {
			arc.Missing = append(arc.Missing, m.ID)
		}
		for _, x := range m.Media {
			arc.Stats.MediaFiles++
			switch x.Kind {
			case "image":
				arc.Stats.Images++
			case "video":
				arc.Stats.Videos++
			case "audio":
				arc.Stats.Audio++
			default:
				arc.Stats.Files++
			}
		}
		arc.Messages = append(arc.Messages, m)
		if progress != nil && ((index+1)%stride == 0 || index+1 == len(raw.Messages)) {
			progress(index+1, len(raw.Messages))
		}
	}
	arc.Stats.Messages = len(arc.Messages)
	arc.Stats.MissingMedia = len(arc.Missing)

	for _, p := range unmatched {
		arc.Unmatched = append(arc.Unmatched, p)
	}
	for _, files := range mediaByID {
		for _, x := range files {
			if !used[x.Path] {
				arc.Unmatched = append(arc.Unmatched, x.Path)
			}
		}
	}
	sort.Strings(arc.Unmatched)
	arc.Stats.UnmatchedFiles = len(arc.Unmatched)
	return arc, nil
}

func normalizeMessage(r map[string]any) Message {
	id := AnyString(r["id"])
	typ := AnyString(r["type"])
	if typ == "" {
		typ = "message"
	}
	date := AnyString(r["date"])
	ts := parseTimestamp(r, date)
	text := extractText(r["text"])
	entities := extractEntities(r["text_entities"], text)
	if text == "" && len(entities) > 0 {
		var sb strings.Builder
		for _, e := range entities {
			sb.WriteString(e.Text)
		}
		text = sb.String()
	}
	mediaType := AnyString(r["media_type"])
	expected := MessageExpectsMedia(r, mediaType)
	edited := AnyString(r["edited"])
	return Message{
		ID: id, Type: typ, Date: date, TS: ts,
		Edited: edited, EditedTS: ParseAnyTimestamp(r["edited_unixtime"], edited),
		From: AnyString(r["from"]), FromID: AnyString(r["from_id"]),
		Text: text, Entities: entities,
		ReplyTo:       AnyString(r["reply_to_message_id"]),
		ForwardedFrom: FirstNonEmpty(AnyString(r["forwarded_from"]), AnyString(r["forwarded_from_name"])),
		ViaBot:        FirstNonEmpty(AnyString(r["via_bot"]), AnyString(r["via_bot_username"])),
		GroupedID:     FirstNonEmpty(AnyString(r["grouped_id"]), AnyString(r["media_group_id"]), AnyString(r["group_id"])),
		Views:         AnyInt64(r["views"]),
		Reactions:     extractReactions(r["reactions"]),
		MediaType:     mediaType,
		ExpectedMedia: expected,
		ExpectedSize:  AnyInt64(r["file_size"]),
	}
}

func ParseAnyTimestamp(v any, fallback string) int64 {
	if s := AnyString(v); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	}
	if fallback != "" {
		for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(l, fallback); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

func extractReactions(v any) []Reaction {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]Reaction, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		emoji := FirstNonEmpty(AnyString(m["emoji"]), AnyString(m["reaction"]), AnyString(m["emoticon"]))
		count := int(AnyInt64(m["count"]))
		if emoji != "" {
			out = append(out, Reaction{Emoji: emoji, Count: count})
		}
	}
	return out
}

func parseTimestamp(r map[string]any, date string) int64 {
	if s := AnyString(r["date_unixtime"]); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	}
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(l, date); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func extractText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, it := range x {
			switch y := it.(type) {
			case string:
				b.WriteString(y)
			case map[string]any:
				b.WriteString(AnyString(y["text"]))
			}
		}
		return b.String()
	default:
		return ""
	}
}

func extractEntities(v any, fallback string) []Entity {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		if fallback == "" {
			return nil
		}
		return []Entity{{Type: "plain", Text: fallback}}
	}
	out := make([]Entity, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		txt := AnyString(m["text"])
		if txt == "" {
			continue
		}
		href := FirstNonEmpty(AnyString(m["href"]), AnyString(m["url"]))
		out = append(out, Entity{Type: AnyString(m["type"]), Text: txt, Href: href})
	}
	if len(out) == 0 && fallback != "" {
		out = append(out, Entity{Type: "plain", Text: fallback})
	}
	return out
}

func MessageExpectsMedia(r map[string]any, mediaType string) bool {
	if mediaType != "" {
		return true
	}
	for _, k := range []string{"photo", "file", "sticker_emoji"} {
		v, ok := r[k]
		if !ok || v == nil {
			continue
		}
		if s := strings.TrimSpace(AnyString(v)); s != "" {
			return true
		}
		if _, ok := v.(map[string]any); ok {
			return true
		}
	}
	return false
}

var reMsg = regexp.MustCompile(`(?i)^msg_(\d+)__`)
var reTdlDefault = regexp.MustCompile(`^-?\d+_(\d+)_`)

// IsIncompleteMediaFile identifies transfer and download staging files.
func IsIncompleteMediaFile(name string) bool {
	base := strings.ToLower(filepath.Base(name))
	return strings.HasSuffix(base, ".tak-part") || strings.HasSuffix(base, ".partial") ||
		strings.HasSuffix(base, ".tmp") || strings.HasSuffix(base, ".download") ||
		strings.HasSuffix(base, ".part") || strings.HasSuffix(base, ".part.meta")
}

// MessageIDFromFilename extracts a Telegram message id from finished tdl media.
func MessageIDFromFilename(base string) string {
	if IsIncompleteMediaFile(base) || IsThumbnailFile(base) {
		return ""
	}
	if m := reMsg.FindStringSubmatch(base); len(m) == 2 {
		return m[1]
	}
	if m := reTdlDefault.FindStringSubmatch(base); len(m) == 2 {
		return m[1]
	}
	return ""
}

func ScanMedia(dir string) (map[string][]Media, []string, error) {
	return ScanMediaContext(context.Background(), dir)
}

func ScanMediaContext(ctx context.Context, dir string) (map[string][]Media, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	type result struct {
		by        map[string][]Media
		unmatched []string
		err       error
	}
	done := make(chan result, 1)
	go func() {
		by, unmatched, err := scanMedia(dir)
		done <- result{by: by, unmatched: unmatched, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case r := <-done:
		return r.by, r.unmatched, r.err
	}
}

func scanMedia(dir string) (map[string][]Media, []string, error) {
	by := map[string][]Media{}
	var unmatched []string
	if info, err := os.Lstat(dir); os.IsNotExist(err) {
		return by, unmatched, nil
	} else if err != nil {
		return nil, nil, err
	} else if !info.IsDir() {
		return nil, nil, fmt.Errorf("媒体目录无效: %s", dir)
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		base := d.Name()
		if IsThumbnailFile(base) || IsIncompleteMediaFile(base) {
			return nil
		}
		id := MessageIDFromFilename(base)
		rel, _ := filepath.Rel(filepath.Dir(dir), path)
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		med := Media{Path: rel, Name: base, Kind: MediaKind(base), Size: info.Size(), Ext: strings.TrimPrefix(strings.ToLower(filepath.Ext(base)), ".")}
		if med.Size == 0 || id == "" {
			unmatched = append(unmatched, rel)
			return nil
		}
		by[id] = append(by[id], med)
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("扫描媒体目录失败: %w", err)
	}
	for id := range by {
		sort.Slice(by[id], func(i, j int) bool { return by[id][i].Name < by[id][j].Name })
	}
	return by, unmatched, nil
}

// IsThumbnailFile reports inline video thumbnails exported by Telegram
// Desktop, e.g. IMG_6471.MP4_thumb.jpg. They are previews, never media items.
func IsThumbnailFile(name string) bool {
	base := strings.ToLower(filepath.Base(name))
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		if strings.HasSuffix(base, "_thumb"+ext) {
			return true
		}
	}
	return false
}

func MediaKind(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".avif", ".heic":
		return "image"
	case ".mp4", ".webm", ".mov", ".m4v", ".mkv", ".avi", ".3gp":
		return "video"
	case ".mp3", ".m4a", ".aac", ".wav", ".ogg", ".opus", ".flac":
		return "audio"
	default:
		return "file"
	}
}

// IsDocumentKind reports the files TAK stores separately from playable media.
func IsDocumentKind(name string) bool { return MediaKind(name) == "file" }

func AnyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		if string(b) == "null" {
			return ""
		}
		return strings.Trim(string(b), `"`)
	}
}

func AnyInt64(v any) int64 {
	s := AnyString(v)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f)
	}
	return 0
}

func FirstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func ArchiveTimeRange(a *Archive) (first, last int64) {
	for _, m := range a.Messages {
		if m.TS <= 0 {
			continue
		}
		if first == 0 || m.TS < first {
			first = m.TS
		}
		if m.TS > last {
			last = m.TS
		}
	}
	return
}

func ReportFromArchive(a *Archive) Report {
	status := "ok"
	if a.Stats.MissingMedia > 0 || a.Stats.SizeMismatch > 0 {
		status = "warning"
	}
	return Report{Version: model.Version, GeneratedAt: a.GeneratedAt, Chat: a.Chat, Stats: a.Stats, Missing: a.Missing, Unmatched: a.Unmatched, Status: status}
}
