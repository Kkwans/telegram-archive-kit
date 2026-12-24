package main

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type MaintenanceStatsDTO struct {
	LogBytes       int64 `json:"logBytes"`
	LogCount       int   `json:"logCount"`
	TempCacheBytes int64 `json:"tempCacheBytes"`
	TempCacheCount int   `json:"tempCacheCount"`
	PartCacheBytes int64 `json:"partCacheBytes"`
	PartCacheCount int   `json:"partCacheCount"`
}

type MaintenanceCleanResultDTO struct {
	RemovedFiles int                 `json:"removedFiles"`
	FreedBytes   int64               `json:"freedBytes"`
	Stats        MaintenanceStatsDTO `json:"stats"`
}

func desktopCacheBaseDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, "TelegramArchiveKit")
}

func (b *Bridge) maintenancePaths() (logsDir, desktopLogPath, configDir string, tempCacheDirs []string, partCacheDir string) {
	if b.facade != nil {
		logsDir = b.facade.LogsDir()
		configDir = b.facade.ConfigDir()
	}
	seen := make(map[string]bool)
	addTemp := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(dir))
		if seen[key] {
			return
		}
		seen[key] = true
		tempCacheDirs = append(tempCacheDirs, filepath.Clean(dir))
	}
	// Include both current Local cache paths and legacy Roaming paths so
	// existing playback-cache and remote-cache directories are always visible
	// and cleanable.
	if cacheBase := desktopCacheBaseDir(); cacheBase != "" {
		desktopLogPath = filepath.Join(cacheBase, "desktop.log")
		addTemp(filepath.Join(cacheBase, "remote-cache"))
		addTemp(filepath.Join(cacheBase, "playback-cache"))
		partCacheDir = filepath.Join(cacheBase, "dl-cache")
	}
	if configDir != "" {
		addTemp(filepath.Join(configDir, "remote-cache"))
		addTemp(filepath.Join(configDir, "playback-cache"))
	}
	return
}

func measureDirFiles(root string, filter func(path string, info fs.FileInfo) bool) (int64, int) {
	if strings.TrimSpace(root) == "" {
		return 0, 0
	}
	var totalBytes int64
	var count int
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if filter != nil && !filter(path, info) {
			return nil
		}
		totalBytes += info.Size()
		count++
		return nil
	})
	return totalBytes, count
}

func (b *Bridge) maintenanceStats() MaintenanceStatsDTO {
	logsDir, desktopLogPath, configDir, tempCacheDirs, partCacheDir := b.maintenancePaths()
	var out MaintenanceStatsDTO

	lb, lc := measureDirFiles(logsDir, func(path string, _ fs.FileInfo) bool {
		ext := strings.ToLower(filepath.Ext(path))
		return ext == ".log" || ext == ".txt"
	})
	out.LogBytes += lb
	out.LogCount += lc

	if desktopLogPath != "" {
		if info, err := os.Stat(desktopLogPath); err == nil && info.Mode().IsRegular() {
			out.LogBytes += info.Size()
			out.LogCount++
		}
	}
	if configDir != "" {
		if entries, err := os.ReadDir(configDir); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := strings.ToLower(e.Name())
				if strings.HasPrefix(name, "rclone-mount-") && strings.HasSuffix(name, ".log") {
					if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
						out.LogBytes += info.Size()
						out.LogCount++
					}
				}
			}
		}
	}

	for _, dir := range tempCacheDirs {
		tb, tc := measureDirFiles(dir, nil)
		out.TempCacheBytes += tb
		out.TempCacheCount += tc
	}
	out.PartCacheBytes, out.PartCacheCount = measureDirFiles(partCacheDir, nil)
	return out
}

func cleanFilesInDir(root string, cutoff time.Time, protectRecent time.Duration, filter func(path string) bool) (removed int, freed int64) {
	if strings.TrimSpace(root) == "" {
		return 0, 0
	}
	now := time.Now()
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filter != nil && !filter(path) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if protectRecent > 0 && now.Sub(info.ModTime()) < protectRecent {
			return nil
		}
		if !cutoff.IsZero() && info.ModTime().After(cutoff) {
			return nil
		}
		size := info.Size()
		if os.Remove(path) == nil {
			removed++
			freed += size
		}
		return nil
	})
	// Prune empty subdirectories left behind.
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && path != root {
			dirs = append(dirs, path)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
	return removed, freed
}

// truncateDesktopLog safely shrinks or clears the active desktop.log file
// without unlinking its open Windows file handle.
func truncateDesktopLog(path string, keepTailBytes int64) int64 {
	if strings.TrimSpace(path) == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	origSize := info.Size()
	if origSize == 0 || (keepTailBytes > 0 && origSize <= keepTailBytes) {
		return 0
	}
	var tail []byte
	if keepTailBytes > 0 {
		if f, err := os.Open(path); err == nil {
			if _, err := f.Seek(origSize-keepTailBytes, 0); err == nil {
				buf := make([]byte, keepTailBytes)
				if n, _ := f.Read(buf); n > 0 {
					tail = buf[:n]
				}
			}
			_ = f.Close()
		}
	}
	if err := os.Truncate(path, 0); err != nil {
		return 0
	}
	if len(tail) > 0 {
		if f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0644); err == nil {
			_, _ = f.Write(tail)
			_ = f.Close()
		}
	}
	freed := origSize - int64(len(tail))
	if freed < 0 {
		freed = 0
	}
	return freed
}

func (b *Bridge) cleanMaintenance(target string, olderThanHours int) MaintenanceCleanResultDTO {
	logsDir, desktopLogPath, configDir, tempCacheDirs, partCacheDir := b.maintenancePaths()
	var cutoff time.Time
	if olderThanHours > 0 {
		cutoff = time.Now().Add(-time.Duration(olderThanHours) * time.Hour)
	}
	var removed int
	var freed int64

	cleanLogs := func() {
		r, f := cleanFilesInDir(logsDir, cutoff, 0, func(path string) bool {
			ext := strings.ToLower(filepath.Ext(path))
			return ext == ".log" || ext == ".txt"
		})
		removed += r
		freed += f

		if configDir != "" {
			if entries, err := os.ReadDir(configDir); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					name := strings.ToLower(e.Name())
					if strings.HasPrefix(name, "rclone-mount-") && strings.HasSuffix(name, ".log") {
						info, ierr := e.Info()
						if ierr != nil || !info.Mode().IsRegular() {
							continue
						}
						if !cutoff.IsZero() && info.ModTime().After(cutoff) {
							continue
						}
						full := filepath.Join(configDir, e.Name())
						if os.Remove(full) == nil {
							removed++
							freed += info.Size()
						}
					}
				}
			}
		}

		if desktopLogPath != "" {
			if olderThanHours <= 0 {
				if df := truncateDesktopLog(desktopLogPath, 0); df > 0 {
					freed += df
					removed++
				}
			} else if info, err := os.Stat(desktopLogPath); err == nil && info.Size() > 20<<20 {
				if df := truncateDesktopLog(desktopLogPath, 256<<10); df > 0 {
					freed += df
					removed++
				}
			}
		}
	}

	cleanTempCaches := func() {
		for _, dir := range tempCacheDirs {
			r, f := cleanFilesInDir(dir, cutoff, 0, nil)
			removed += r
			freed += f
		}
	}

	switch strings.TrimSpace(strings.ToLower(target)) {
	case "logs":
		cleanLogs()
	case "temp-cache":
		cleanTempCaches()
	case "part-cache":
		protect := time.Duration(0)
		if b.facade != nil && b.facade.Running() {
			protect = 2 * time.Hour
		}
		r, f := cleanFilesInDir(partCacheDir, cutoff, protect, nil)
		removed += r
		freed += f
	case "all":
		cleanLogs()
		cleanTempCaches()
	}

	return MaintenanceCleanResultDTO{
		RemovedFiles: removed,
		FreedBytes:   freed,
		Stats:        b.maintenanceStats(),
	}
}

func (b *Bridge) startLogCleaner() {
	go func() {
		// Short initial delay after startup so app launch stays instant.
		select {
		case <-time.After(15 * time.Second):
		}
		runOnce := func() {
			if b.shuttingDown.Load() || b.facade == nil {
				return
			}
			settings := b.facade.GetSettings()
			if !settings.AutoCleanLogs {
				return
			}
			hours := settings.LogRetentionHours
			if hours < 1 {
				hours = 72
			}
			res := b.cleanMaintenance("logs", hours)
			if res.RemovedFiles > 0 || res.FreedBytes > 0 {
				log.Printf("auto-clean-logs: retention=%dh removed=%d freed=%.2fMB",
					hours, res.RemovedFiles, float64(res.FreedBytes)/(1024*1024))
			}
		}
		runOnce()
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			if b.shuttingDown.Load() {
				return
			}
			runOnce()
		}
	}()
}
