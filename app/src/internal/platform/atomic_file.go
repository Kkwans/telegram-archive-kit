package platform

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const atomicVerifyFullLimit = 1 << 20 // 1 MiB

// AtomicWriteFile replaces a file only after the complete replacement is flushed.
// On session-managed rclone/WinFsp mounts with deferred write-back, temp-file
// rename can silently strand the payload in the VFS cache and leave the target
// zero-byte or stale, so those writes truncate-write directly and verify.
func AtomicWriteFile(path string, data []byte, mode os.FileMode) error {
	if IsManagedRemoteDrive(path) {
		return writeFileDirectVerified(path, data, mode)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tak-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := renameWithRetry(f.Name(), path); err != nil {
		return err
	}
	if remote, _ := NetworkPathKind(path); remote {
		if err := verifyWrittenFile(path, data); err != nil {
			return writeFileDirectVerified(path, data, mode)
		}
	}
	return nil
}

func writeFileDirectVerified(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return verifyWrittenFile(path, data)
}

func verifyWrittenFile(path string, data []byte) error {
	if len(data) <= atomicVerifyFullLimit {
		got, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("校验写入文件失败: %w", err)
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("写入文件校验不一致: expected %d bytes, got %d bytes", len(data), len(got))
		}
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("校验写入文件失败: %w", err)
	}
	if info.Size() != int64(len(data)) {
		return fmt.Errorf("写入文件大小不一致: expected %d bytes, got %d bytes", len(data), info.Size())
	}
	return nil
}

func renameWithRetry(src, dst string) error {
	backoffs := [...]time.Duration{10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond}
	var err error
	for attempt := 0; ; attempt++ {
		err = os.Rename(src, dst)
		if err == nil || !isTransientRenameErr(err) || attempt >= len(backoffs) {
			return err
		}
		time.Sleep(backoffs[attempt])
	}
}

func isTransientRenameErr(err error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	// ERROR_ACCESS_DENIED (5), ERROR_SHARING_VIOLATION (32), ERROR_LOCK_VIOLATION (33)
	return errno == syscall.Errno(5) || errno == syscall.Errno(32) || errno == syscall.Errno(33)
}
