package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"telegramarchivekit/internal/platform"
)

type transferFile struct {
	Src         string
	Dst         string
	Rel         string
	Size        int64
	Mode        fs.FileMode
	Mod         time.Time
	verifiedMod time.Time
}

type Progress struct {
	Stage        string
	FilesDone    int
	FilesTotal   int
	BytesDone    int64
	BytesTotal   int64
	SessionBytes int64
	Current      string
	Copied       int
	Skipped      int
	StartedAt    time.Time
	InstantMove  bool
}

type Result struct {
	Copied  int
	Skipped int
	Bytes   int64
}

// sameVolume is deliberately conservative. On Windows drive letters / UNC roots are
// stable enough for deciding whether os.Rename can be expected to be metadata-only.
func SameVolume(a, b string) bool {
	va := strings.TrimSpace(filepath.VolumeName(filepath.Clean(a)))
	vb := strings.TrimSpace(filepath.VolumeName(filepath.Clean(b)))
	if va == "" || vb == "" {
		return false
	}
	return strings.EqualFold(va, vb)
}

func scanTransfer(ctx context.Context, src, dst string, update func(Progress)) ([]transferFile, []string, int64, error) {
	var dirs []string
	var files []transferFile
	totalBytes := int64(0)
	scanned := 0
	started := time.Now()
	last := time.Time{}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		info, er := d.Info()
		if er != nil {
			return er
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("无法迁移链接或特殊文件：%s", path)
		}
		rel, er := filepath.Rel(src, path)
		if er != nil {
			return er
		}
		files = append(files, transferFile{Src: path, Dst: filepath.Join(dst, rel), Rel: rel, Size: info.Size(), Mode: info.Mode(), Mod: info.ModTime()})
		totalBytes += max(int64(0), info.Size())
		scanned++
		if update != nil && (last.IsZero() || time.Since(last) >= 140*time.Millisecond) {
			update(Progress{Stage: "正在扫描源目录", FilesDone: scanned, FilesTotal: scanned, BytesDone: totalBytes, BytesTotal: totalBytes, Current: rel, StartedAt: started})
			last = time.Now()
		}
		return nil
	})
	return files, dirs, totalBytes, err
}

func copyOneFile(ctx context.Context, f transferFile, copiedBytes *atomic.Int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Dst), 0755); err != nil {
		return err
	}
	// Never expose a partially-copied destination under the final filename. This is
	// what makes cancellation / crash recovery safe and makes the next run resumable.
	in, err := os.Open(f.Src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(f.Dst), ".copy-*.tak-part")
	if err != nil {
		return err
	}
	tmp := out.Name()
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	// A single sequential stream is intentionally used for archive migration. It
	// avoids seek thrashing and keeps Windows responsive while copying large media
	// between different disks. Download concurrency is a separate concern.
	buf := make([]byte, 4*1024*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			wn, werr := out.Write(buf[:n])
			if werr != nil {
				return werr
			}
			if wn != n {
				return io.ErrShortWrite
			}
			written += int64(n)
			copiedBytes.Add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if st, err := in.Stat(); err != nil || written != f.Size || st.Size() != f.Size || !st.ModTime().Equal(f.Mod) {
		return fmt.Errorf("复制期间源文件发生变化或已不可读：%s", f.Rel)
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(tmp, f.Mod, f.Mod)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, f.Mode.Perm()); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.Dst); err != nil {
		return err
	}
	ok = true
	return nil
}

// DirIncremental performs an incremental, cancel-safe directory transfer.
// For moves on the same volume it first tries an O(1) rename. Across volumes it
// copies in background-I/O mode and deletes the source only after every file is safe.
func DirIncremental(ctx context.Context, src, dst string, move bool, update func(Progress)) (Result, error) {
	var result Result
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return result, errors.New("缺少迁移目录")
	}
	src = filepath.Clean(src)
	dst = filepath.Clean(dst)
	if err := ctx.Err(); err != nil {
		return result, err
	}
	same, err := checkTransferRoots(src, dst)
	if err != nil || same {
		return result, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return result, err
	}
	if move && SameVolume(src, dst) {
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			if update != nil {
				update(Progress{Stage: "同一磁盘，正在快速移动目录", StartedAt: time.Now()})
			}
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if err := os.Rename(src, dst); err == nil {
				if update != nil {
					update(Progress{Stage: "完成", InstantMove: true, StartedAt: time.Now()})
				}
				return result, nil
			}
		}
	}

	started := time.Now()
	files, dirs, totalBytes, err := scanTransfer(ctx, src, dst, update)
	if err != nil {
		return result, err
	}
	// Cross-volume archive moves can be tens or hundreds of GB. Windows background
	// processing mode lowers CPU *and disk I/O* priority so the desktop/IME stays
	// responsive instead of letting a bulk copy monopolize storage latency.
	endBackground := platform.Background()
	defer endBackground()

	// Use the original inventory. A second recursive walk could include
	// newly created children and would not describe what was copied.
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		rel, err := filepath.Rel(src, dir)
		if err != nil {
			return result, err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(target, 0755); err != nil {
			return result, err
		}
		if st, err := os.Lstat(target); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return result, fmt.Errorf("目标子目录不是普通目录：%s", rel)
		}
	}
	var copiedBytes atomic.Int64
	// Existing completed files count toward overall progress immediately.
	skippedBytes := int64(0)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		di, er := os.Lstat(f.Dst)
		if os.IsNotExist(er) {
			continue
		}
		if er != nil {
			return result, er
		}
		if !di.Mode().IsRegular() {
			return result, fmt.Errorf("目标文件位置已被目录或链接占用：%s", f.Rel)
		}
		if move && di.Size() != f.Size {
			return result, fmt.Errorf("目标存在不同的同名文件，已保留源和目标：%s", f.Rel)
		}
		if di.Size() == f.Size && (move || f.Size > 0) {
			skippedBytes += f.Size
		}
	}
	copiedBytes.Store(skippedBytes)
	lastNotify := time.Time{}
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if di, er := os.Lstat(f.Dst); er == nil && di.Mode().IsRegular() && di.Size() == f.Size && (move || f.Size > 0) {
			result.Skipped++
			if update != nil && (lastNotify.IsZero() || time.Since(lastNotify) > 120*time.Millisecond) {
				update(Progress{Stage: "正在迁移文件", FilesDone: i + 1, FilesTotal: len(files), BytesDone: copiedBytes.Load(), BytesTotal: totalBytes, SessionBytes: copiedBytes.Load() - skippedBytes, Current: f.Rel, Copied: result.Copied, Skipped: result.Skipped, StartedAt: started})
				lastNotify = time.Now()
			}
			continue
		}
		before := copiedBytes.Load()
		doneCh := make(chan error, 1)
		go func(tf transferFile) { doneCh <- copyOneFile(ctx, tf, &copiedBytes) }(f)
		ticker := time.NewTicker(180 * time.Millisecond)
		copying := true
		for copying {
			select {
			case er := <-doneCh:
				ticker.Stop()
				if er != nil {
					return result, er
				}
				result.Copied++
				result.Bytes += copiedBytes.Load() - before
				copying = false
			case <-ticker.C:
				if update != nil {
					update(Progress{Stage: "正在迁移文件", FilesDone: i, FilesTotal: len(files), BytesDone: copiedBytes.Load(), BytesTotal: totalBytes, SessionBytes: copiedBytes.Load() - skippedBytes, Current: f.Rel, Copied: result.Copied, Skipped: result.Skipped, StartedAt: started})
				}
			case <-ctx.Done():
				ticker.Stop()
				<-doneCh
				return result, ctx.Err()
			}
		}
		if update != nil {
			update(Progress{Stage: "正在迁移文件", FilesDone: i + 1, FilesTotal: len(files), BytesDone: copiedBytes.Load(), BytesTotal: totalBytes, SessionBytes: copiedBytes.Load() - skippedBytes, Current: f.Rel, Copied: result.Copied, Skipped: result.Skipped, StartedAt: started})
		}
	}
	if move {
		var checked int64
		var completed int
		verificationStart := time.Now()
		last := time.Time{}
		report := func(f transferFile, n int64) {
			checked += n
			if update != nil && (last.IsZero() || time.Since(last) > 200*time.Millisecond || checked == totalBytes) {
				update(Progress{Stage: "正在核对源文件与副本", BytesDone: checked, BytesTotal: totalBytes, SessionBytes: checked, Current: f.Rel, FilesDone: completed, FilesTotal: len(files), Copied: result.Copied, Skipped: result.Skipped, StartedAt: verificationStart})
				last = time.Now()
			}
		}
		left, right := make([]byte, 512<<10), make([]byte, 512<<10)
		for i, f := range files {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if err := verifyPair(ctx, &files[i], left, right, report); err != nil {
				return result, err
			}
			completed++
			if f.Size == 0 {
				report(f, 0)
			}
		}
		if update != nil {
			update(Progress{Stage: "复制完成，正在清理源目录", FilesDone: len(files), FilesTotal: len(files), BytesDone: totalBytes, BytesTotal: totalBytes, SessionBytes: totalBytes - skippedBytes, Copied: result.Copied, Skipped: result.Skipped, StartedAt: started})
		}
		if err := finishMove(ctx, files, dirs); err != nil {
			return result, err
		}
	}
	if update != nil {
		update(Progress{Stage: "完成", FilesDone: len(files), FilesTotal: len(files), BytesDone: totalBytes, BytesTotal: totalBytes, SessionBytes: totalBytes - skippedBytes, Copied: result.Copied, Skipped: result.Skipped, StartedAt: started})
	}
	return result, nil
}

// Resolve the existing prefix even if the new destination has not been created.
func physicalRoot(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var suffix string
	for {
		_, err = os.Lstat(p)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(p) == p {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(p), suffix)
		p = filepath.Dir(p)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, suffix), nil
}

func checkTransferRoots(src, dst string) (bool, error) {
	info, err := os.Lstat(src)
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("迁移来源必须是普通目录")
	}
	a, err := physicalRoot(src)
	if err != nil {
		return false, err
	}
	b, err := physicalRoot(dst)
	if err != nil {
		return false, err
	}
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		if rel, err := filepath.Rel(pair[0], pair[1]); err == nil && filepath.IsLocal(rel) {
			if rel == "." {
				return true, nil
			}
			return false, errors.New("源目录和目标目录不能互相包含")
		}
	}
	return false, nil
}

// A same-sized file can be reused for a copy, but a destructive move needs
// content verification before removing the only other copy.
func finishMove(ctx context.Context, files []transferFile, dirs []string) error {
	// Abort before deleting any file if the directory changed during the
	// copy. Never clean a newly discovered child as part of the old job.
	known := make(map[string]bool, len(dirs)+len(files))
	for _, d := range dirs {
		known[d] = true
	}
	for _, f := range files {
		known[f.Src] = true
	}
	if len(dirs) == 0 {
		return errors.New("没有可清理的源目录")
	}
	err := filepath.WalkDir(dirs[0], func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !known[path] {
			return errors.New("迁移期间源目录出现新文件，已保留原目录")
		}
		delete(known, path)
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	if len(known) > 0 {
		return errors.New("迁移期间源目录发生变化，已停止清理")
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		src, err := os.Lstat(f.Src)
		if err != nil || !src.Mode().IsRegular() || src.Size() != f.Size || !src.ModTime().Equal(f.Mod) {
			return fmt.Errorf("清理前源文件发生变化：%s", f.Rel)
		}
		dst, err := os.Lstat(f.Dst)
		if err != nil || !dst.Mode().IsRegular() || dst.Size() != f.Size || !dst.ModTime().Equal(f.verifiedMod) {
			return fmt.Errorf("清理前目标文件不可用：%s", f.Rel)
		}
		if err := os.Remove(f.Src); err != nil {
			return err
		}
	}
	// Nonrecursive removal preserves any files added after the scan.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Remove(dirs[i]); err != nil {
			return fmt.Errorf("源目录仍有新文件或无法移除，未清理剩余内容：%w", err)
		}
	}
	return nil
}

func verifyPair(ctx context.Context, f *transferFile, a, b []byte, report func(transferFile, int64)) error {
	src, err := os.Open(f.Src)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Open(f.Dst)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, file := range []*os.File{src, dst} {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != f.Size {
			return fmt.Errorf("文件大小发生变化，已停止清理：%s", f.Rel)
		}
		if file == dst {
			f.verifiedMod = info.ModTime()
		}
	}
	for remain := f.Size; remain > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(int64(len(a)), remain)
		if _, err := io.ReadFull(src, a[:n]); err != nil {
			return err
		}
		if _, err := io.ReadFull(dst, b[:n]); err != nil {
			return err
		}
		if !bytes.Equal(a[:n], b[:n]) {
			return fmt.Errorf("同名文件内容不一致，已保留源和目标：%s", f.Rel)
		}
		remain -= n
		report(*f, n)
	}
	return nil
}

func CopyDirIncremental(src, dst string) (copied, skipped int, err error) {
	r, err := DirIncremental(context.Background(), src, dst, false, nil)
	return r.Copied, r.Skipped, err
}

func MoveDirSafe(src, dst string) error {
	_, err := DirIncremental(context.Background(), src, dst, true, nil)
	return err
}

func ETA(p Progress) time.Duration {
	if p.BytesDone <= 0 || p.BytesTotal <= p.BytesDone || p.StartedAt.IsZero() {
		return 0
	}
	elapsed := time.Since(p.StartedAt)
	if elapsed < 1200*time.Millisecond {
		return 0
	}
	session := p.SessionBytes
	if session <= 0 {
		return 0
	}
	speed := float64(session) / elapsed.Seconds()
	if speed <= 0 {
		return 0
	}
	return time.Duration(float64(p.BytesTotal-p.BytesDone)/speed) * time.Second
}

func Speed(p Progress) float64 {
	if p.SessionBytes <= 0 || p.StartedAt.IsZero() {
		return 0
	}
	elapsed := time.Since(p.StartedAt).Seconds()
	if elapsed <= 0 {
		return 0
	}
	return float64(p.SessionBytes) / elapsed
}

var ErrCancelled = errors.New("用户已取消文件迁移；已完成文件会保留，下次可继续")
