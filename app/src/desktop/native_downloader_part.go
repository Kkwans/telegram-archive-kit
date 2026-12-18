package main

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"telegramarchivekit/internal/platform"
)

const (
	// Telegram upload.getFile accepts chunks up to 512 KB (must be divisible by 4 KB
	// and divide 1 MB evenly). 512 KB maximizes throughput while keeping bitset
	// metadata tiny (a 5 GB video = ~10,240 chunks = 1.28 KB bitset!).
	nativeChunkSize = 512 * 1024
	partMetaVersion = 1
)

type partMeta struct {
	Version     int    `json:"version"`
	ChatID      int64  `json:"chatId"`
	MsgID       int    `json:"msgId"`
	DocID       int64  `json:"docId"`
	TotalSize   int64  `json:"totalSize"`
	ChunkSize   int    `json:"chunkSize"`
	TotalChunks int    `json:"totalChunks"`
	FileName    string `json:"fileName"`
	BitsBase64  string `json:"bits"`
	UpdatedAt   int64  `json:"updatedAt"`
}

func nativePartCacheDir(baseOverride, libraryRoot, slug string) (string, error) {
	base := strings.TrimSpace(baseOverride)
	if base == "" {
		cacheRoot, err := os.UserCacheDir()
		if err != nil || strings.TrimSpace(cacheRoot) == "" {
			cacheRoot = os.TempDir()
		}
		base = filepath.Join(cacheRoot, "TelegramArchiveKit", "dl-cache")
	}
	normRoot := strings.ToLower(filepath.Clean(strings.TrimSpace(libraryRoot)))
	sum := sha1.Sum([]byte(normRoot))
	libHash := hex.EncodeToString(sum[:6])
	safeSlug := sanitizeNativeFileName(slug)
	if safeSlug == "" {
		safeSlug = "chat"
	}
	dir := filepath.Join(base, libHash, safeSlug)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

func partPaths(cacheDir string, msgID int) (dataPath, metaPath string) {
	prefix := fmt.Sprintf("msg_%d", msgID)
	return filepath.Join(cacheDir, prefix+".part"), filepath.Join(cacheDir, prefix+".part.meta")
}

// peekPartResumedBytes reads an existing .part.meta file (if present and its
// companion .part file exists) and returns how many bytes are already stored
// locally for this message. Used at task start so the UI immediately reflects
// preserved resume progress without inflating live download speed.
func peekPartResumedBytes(cacheDir string, chatID int64, msgID int) int64 {
	dataPath, metaPath := partPaths(cacheDir, msgID)
	info, err := os.Stat(dataPath)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return 0
	}
	var m partMeta
	if json.Unmarshal(raw, &m) != nil {
		return 0
	}
	if m.Version != partMetaVersion || m.ChatID != chatID || m.MsgID != msgID || m.DocID == 0 {
		return 0
	}
	_, resumed, _ := m.restoredChunks(info.Size())
	return resumed
}

// A stale bitmap can outlive a truncated part file. Writing a later chunk
// would extend it with zeros, masking the gap during the final size check.
func (m partMeta) restoredChunks(fileSize int64) ([]byte, int64, bool) {
	if m.TotalSize <= 0 || fileSize > m.TotalSize || m.ChunkSize != nativeChunkSize ||
		int64(m.TotalChunks) != 1+(m.TotalSize-1)/nativeChunkSize {
		return nil, 0, false
	}
	bits, err := base64.StdEncoding.DecodeString(m.BitsBase64)
	if err != nil || len(bits) != (m.TotalChunks+7)/8 {
		return nil, 0, false
	}
	var sum int64
	repaired := false
	for idx := 0; idx < m.TotalChunks; idx++ {
		if bitGet(bits, idx) {
			size := chunkExpectedLen(idx, m.ChunkSize, m.TotalSize)
			if int64(idx)*nativeChunkSize+size > fileSize {
				bits[idx/8] &^= 1 << uint(idx%8)
				repaired = true
				continue
			}
			sum += size
		}
	}
	return bits, sum, repaired
}

type partFile struct {
	dataPath    string
	metaPath    string
	file        *os.File
	chatID      int64
	msgID       int
	docID       int64
	totalSize   int64
	chunkSize   int
	totalChunks int
	fileName    string

	mu          sync.Mutex
	bits        []byte
	dirtyChunks int
	lastFlush   time.Time
	doneBytes   atomic.Int64
	resumed     int64
	closed      bool
}

func openPartFile(cacheDir string, chatID int64, msgID int, docID, totalSize int64, fileName string) (*partFile, error) {
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		return nil, err
	}
	dataPath, metaPath := partPaths(cacheDir, msgID)
	chunkSize := nativeChunkSize
	totalChunks := 0
	if totalSize > 0 {
		totalChunks = int(1 + (totalSize-1)/int64(chunkSize))
	}
	bitBytes := (totalChunks + 7) / 8

	var restoredBits []byte
	var resumed int64
	var repaired bool
	if totalSize > 0 && docID != 0 {
		if raw, err := os.ReadFile(metaPath); err == nil {
			var m partMeta
			if json.Unmarshal(raw, &m) == nil &&
				m.Version == partMetaVersion &&
				m.ChatID == chatID &&
				m.MsgID == msgID &&
				m.DocID == docID &&
				m.TotalSize == totalSize &&
				m.ChunkSize == chunkSize &&
				m.TotalChunks == totalChunks {
				if info, serr := os.Stat(dataPath); serr == nil && info.Mode().IsRegular() {
					restoredBits, resumed, repaired = m.restoredChunks(info.Size())
				}
			}
		}
	}

	flags := os.O_CREATE | os.O_RDWR
	if restoredBits == nil {
		flags |= os.O_TRUNC
		restoredBits = make([]byte, bitBytes)
	}
	f, err := os.OpenFile(dataPath, flags, 0644)
	if err != nil {
		return nil, err
	}
	pf := &partFile{
		dataPath:    dataPath,
		metaPath:    metaPath,
		file:        f,
		chatID:      chatID,
		msgID:       msgID,
		docID:       docID,
		totalSize:   totalSize,
		chunkSize:   chunkSize,
		totalChunks: totalChunks,
		fileName:    fileName,
		bits:        restoredBits,
		lastFlush:   time.Now(),
		resumed:     resumed,
	}
	pf.doneBytes.Store(resumed)
	if totalSize > 0 && (resumed == 0 || repaired) {
		// Persist cleared bits before out-of-order writes can extend the file.
		if err := pf.FlushMeta(); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return pf, nil
}

func (p *partFile) ResumedBytes() int64 {
	return p.resumed
}

func (p *partFile) DoneBytes() int64 {
	return p.doneBytes.Load()
}

func (p *partFile) MissingChunks() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	missing := make([]int, 0, p.totalChunks)
	for idx := 0; idx < p.totalChunks; idx++ {
		if !bitGet(p.bits, idx) {
			missing = append(missing, idx)
		}
	}
	return missing
}

func (p *partFile) WriteChunk(idx int, data []byte) error {
	if idx < 0 || idx >= p.totalChunks {
		return fmt.Errorf("chunk index %d out of range [0,%d)", idx, p.totalChunks)
	}
	expected := chunkExpectedLen(idx, p.chunkSize, p.totalSize)
	if int64(len(data)) != expected {
		return fmt.Errorf("chunk %d length mismatch: got %d want %d", idx, len(data), expected)
	}
	offset := int64(idx) * int64(p.chunkSize)
	if _, err := p.file.WriteAt(data, offset); err != nil {
		return err
	}
	p.mu.Lock()
	already := bitGet(p.bits, idx)
	if !already {
		bitSet(p.bits, idx)
		p.doneBytes.Add(int64(len(data)))
		p.dirtyChunks++
	}
	shouldFlush := p.dirtyChunks >= 8 || time.Since(p.lastFlush) >= 2*time.Second
	if shouldFlush {
		p.dirtyChunks = 0
		p.lastFlush = time.Now()
		snap := p.snapshotMetaLocked()
		p.mu.Unlock()
		return writePartMetaAtomic(p.metaPath, snap)
	}
	p.mu.Unlock()
	return nil
}

// WriteSequential appends bytes for unknown-size media (such as photos whose
// exact byte count isn't declared in metadata).
func (p *partFile) WriteSequential(offset int64, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if _, err := p.file.WriteAt(data, offset); err != nil {
		return err
	}
	p.doneBytes.Add(int64(len(data)))
	return nil
}

func (p *partFile) IsComplete() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.totalChunks <= 0 {
		return false
	}
	for idx := 0; idx < p.totalChunks; idx++ {
		if !bitGet(p.bits, idx) {
			return false
		}
	}
	return true
}

func (p *partFile) FlushMeta() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	f := p.file
	snap := p.snapshotMetaLocked()
	p.dirtyChunks = 0
	p.lastFlush = time.Now()
	p.mu.Unlock()

	if f != nil {
		_ = f.Sync()
	}
	if p.totalChunks > 0 {
		return writePartMetaAtomic(p.metaPath, snap)
	}
	return nil
}

func (p *partFile) ClosePreserve() error {
	_ = p.FlushMeta()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	if p.file != nil {
		return p.file.Close()
	}
	return nil
}

// CloseAndDiscard closes and removes a zero-progress .part + .part.meta pair
// so failed attempts that downloaded 0 bytes do not leave empty debris on disk.
func (p *partFile) CloseAndDiscard() error {
	p.mu.Lock()
	if !p.closed && p.file != nil {
		_ = p.file.Close()
		p.closed = true
	}
	p.mu.Unlock()
	_ = os.Remove(p.dataPath)
	_ = os.Remove(p.metaPath)
	return nil
}

// CommitToMediaDir flushes, verifies completeness (when totalSize > 0), copies
// sequentially into mediaDir/<finalName>.tak-tmp -> atomic rename -> finalName,
// and removes the local .part + .part.meta files only after the target exists.
func (p *partFile) CommitToMediaDir(ctx context.Context, mediaDir, finalName string) (string, error) {
	if p.totalSize > 0 && !p.IsComplete() {
		return "", errors.New("part file is incomplete and cannot be committed")
	}
	if err := p.FlushMeta(); err != nil {
		return "", err
	}
	p.mu.Lock()
	if !p.closed && p.file != nil {
		_ = p.file.Close()
		p.closed = true
	}
	p.mu.Unlock()

	if err := os.MkdirAll(mediaDir, 0755); err != nil {
		return "", fmt.Errorf("创建媒体目录失败: %w", err)
	}
	finalPath := filepath.Join(mediaDir, finalName)
	tmpPath := finalPath + ".tak-tmp"

	if err := copyFileSequential(ctx, p.dataPath, tmpPath, p.totalSize); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	// Replace any stale zero-byte target if present.
	if info, err := os.Stat(finalPath); err == nil && info.Size() == 0 {
		_ = os.Remove(finalPath)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		// On some FUSE/rclone mounts, rename over an existing file fails; remove & retry.
		_ = os.Remove(finalPath)
		if err2 := os.Rename(tmpPath, finalPath); err2 != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("写入最终媒体文件失败: %w", err2)
		}
	}
	_ = os.Remove(p.dataPath)
	_ = os.Remove(p.metaPath)
	return finalPath, nil
}

func (p *partFile) snapshotMetaLocked() partMeta {
	bitsCopy := make([]byte, len(p.bits))
	copy(bitsCopy, p.bits)
	return partMeta{
		Version:     partMetaVersion,
		ChatID:      p.chatID,
		MsgID:       p.msgID,
		DocID:       p.docID,
		TotalSize:   p.totalSize,
		ChunkSize:   p.chunkSize,
		TotalChunks: p.totalChunks,
		FileName:    p.fileName,
		BitsBase64:  base64.StdEncoding.EncodeToString(bitsCopy),
		UpdatedAt:   time.Now().UnixMilli(),
	}
}

func writePartMetaAtomic(path string, meta partMeta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(path, raw, 0644)
}

func copyFileSequential(ctx context.Context, srcPath, dstPath string, expectedSize int64) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	buf := make([]byte, 1024*1024) // 1 MB sequential buffer (friendly to FUSE-rclone)
	var written int64
	for {
		if ctx.Err() != nil {
			_ = dst.Close()
			return ctx.Err()
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			written += int64(wn)
			if werr != nil {
				_ = dst.Close()
				return werr
			}
			if wn != n {
				_ = dst.Close()
				return io.ErrShortWrite
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = dst.Close()
			return rerr
		}
	}
	if expectedSize > 0 && written != expectedSize {
		_ = dst.Close()
		return fmt.Errorf("校验写入大小失败: 实际 %d 字节，预期 %d 字节", written, expectedSize)
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

func bitGet(bits []byte, idx int) bool {
	b := idx / 8
	if b < 0 || b >= len(bits) {
		return false
	}
	return bits[b]&(1<<uint(idx%8)) != 0
}

func bitSet(bits []byte, idx int) {
	b := idx / 8
	if b < 0 || b >= len(bits) {
		return
	}
	bits[b] |= 1 << uint(idx%8)
}

func chunkExpectedLen(idx, chunkSize int, totalSize int64) int64 {
	start := int64(idx) * int64(chunkSize)
	rem := totalSize - start
	if rem <= 0 {
		return 0
	}
	if rem > int64(chunkSize) {
		return int64(chunkSize)
	}
	return rem
}

func sanitizeNativeFileName(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			if r < 32 {
				continue
			}
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(strings.Trim(b.String(), "."))
	if len(clean) > 150 {
		ext := filepath.Ext(clean)
		stem := strings.TrimSuffix(clean, ext)
		if len(ext) > 16 {
			ext = ""
		}
		limit := 150 - len(ext)
		if limit < 16 {
			limit = 16
		}
		runes := []rune(stem)
		if len(runes) > limit {
			stem = string(runes[:limit])
		}
		clean = stem + ext
	}
	return clean
}

// finalMediaFileName generates a tdl-compatible filename "<chatID>_<msgID>_<name>"
// so archive.ScanMedia / MessageIDFromFilename indexes it identically to tdl.
func finalMediaFileName(chatID int64, msgID int, rawName, fallbackExt string) string {
	clean := sanitizeNativeFileName(rawName)
	if clean == "" {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(fallbackExt)), ".")
		if ext == "" {
			ext = "bin"
		}
		clean = fmt.Sprintf("media_%d.%s", msgID, ext)
	}
	prefix := fmt.Sprintf("%d_%d_", chatID, msgID)
	if strings.HasPrefix(clean, prefix) {
		return clean
	}
	return prefix + clean
}
