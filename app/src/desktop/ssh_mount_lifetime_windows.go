package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	takapp "telegramarchivekit/internal/app"
	"telegramarchivekit/internal/platform"
)

const (
	sshMountsStartupArg     = "--restore-ssh-mounts"
	sshMountsStartupRegName = "TelegramArchiveKit.SSHMounts"
)

type sshMountRecord struct {
	Endpoint     remoteEndpoint
	Root         string
	Executable   string
	PID          uint32
	Created      windows.Filetime
	FullRoot     bool
	LibraryFree  int64
	LibraryTotal int64
}

func (b *Bridge) sshMountRecordPath(drive string) string {
	return filepath.Join(b.facade.ConfigDir(), "ssh-mounts", drive+".json")
}

func (b *Bridge) rememberSSHMount(drive string, mount *rcloneMount) error {
	record := sshMountRecord{Endpoint: mount.endpoint, Root: mount.libraryRoot, Executable: mount.cmd.Path,
		PID: uint32(mount.cmd.Process.Pid), FullRoot: mount.fullRoot, LibraryFree: mount.libraryFree, LibraryTotal: mount.libraryTotal}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, record.PID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &record.Created, &exited, &kernel, &user); err != nil {
		return err
	}
	file := b.sshMountRecordPath(drive)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(file, data, 0600)
}

func (b *Bridge) adoptSSHMounts() {
	occupied, err := windows.GetLogicalDrives()
	if err != nil {
		return
	}
	for letter := byte('D'); letter <= 'Z'; letter++ {
		if occupied&(1<<(letter-'A')) == 0 {
			continue
		}
		b.adoptSSHDrive(string(letter))
	}
}

// The sign-in process may finish writing its mount record after the UI
// starts. Claim an existing drive only after verifying its process identity.
func (b *Bridge) adoptSSHDrive(drive string) bool {
	b.mountMu.Lock()
	taken := b.mounts[drive] != nil
	b.mountMu.Unlock()
	if taken {
		return false
	}
	raw, err := os.ReadFile(b.sshMountRecordPath(drive))
	if err != nil {
		return false
	}
	var record sshMountRecord
	if json.Unmarshal(raw, &record) != nil || record.Endpoint.Kind != "ssh" || !strings.EqualFold(filepath.VolumeName(record.Root), drive+":") ||
		!strings.EqualFold(filepath.Base(record.Executable), "rclone.exe") {
		return false
	}
	handle, err := verifiedSSHMountProcess(record)
	if err != nil || handle == 0 {
		return false
	}
	mount := &rcloneMount{libraryRoot: record.Root,
		endpoint: record.Endpoint, fullRoot: record.FullRoot, done: make(chan struct{}), processHandle: handle, ready: true,
		markerDir: ":sftp:" + path.Join(record.Endpoint.Path, ".runtime")}
	mount.libraryFree, mount.libraryTotal = record.LibraryFree, record.LibraryTotal
	b.mountMu.Lock()
	if b.mounts[drive] != nil {
		b.mountMu.Unlock()
		_ = windows.CloseHandle(handle)
		return false
	}
	b.mounts[drive] = mount
	b.mountMu.Unlock()
	b.registerMountSpace(mount)
	go b.refreshMountSpace(mount)
	unmark := platform.MarkManagedRemoteDrive(drive)
	go func() {
		_, _ = windows.WaitForSingleObject(handle, windows.INFINITE)
		b.mountMu.Lock()
		unmark()
		if b.mounts[drive] == mount {
			delete(b.mounts, drive)
		}
		close(mount.done)
		b.mountMu.Unlock()
		b.clearMountSpace(mount)
		_ = windows.CloseHandle(handle)
	}()
	return true
}

// Only inspect the selected drive, and never treat an arbitrary occupied
// drive letter as evidence of a successful mount.
func (b *Bridge) adoptSelectedSSHDrive(root string) bool {
	volume := strings.ToUpper(filepath.VolumeName(root))
	if len(volume) != 2 || volume[1] != ':' || volume[0] < 'D' || volume[0] > 'Z' {
		return false
	}
	occupied, err := windows.GetLogicalDrives()
	if err != nil || occupied&(1<<(volume[0]-'A')) == 0 {
		return false
	}
	return b.adoptSSHDrive(volume[:1])
}

func verifiedSSHMountProcess(record sshMountRecord) (windows.Handle, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, record.PID)
	if err != nil {
		return 0, err
	}
	var created, exited, kernel, user windows.Filetime
	path := make([]uint16, 32768)
	size := uint32(len(path))
	if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) == nil && created == record.Created &&
		windows.QueryFullProcessImageName(handle, 0, &path[0], &size) == nil &&
		strings.EqualFold(windows.UTF16ToString(path[:size]), record.Executable) {
		return handle, nil
	}
	_ = windows.CloseHandle(handle)
	return 0, nil
}

func (b *Bridge) existingSSHMount(endpoint remoteEndpoint) string {
	if endpoint.Kind != "ssh" {
		return ""
	}
	b.mountMu.Lock()
	defer b.mountMu.Unlock()
	for drive, mount := range b.mounts {
		if mount.ready && mount.endpoint.Kind == "ssh" && mount.endpoint.same(endpoint) && (endpoint.Drive == "" || endpoint.Drive == drive) {
			return mount.libraryRoot
		}
	}
	return ""
}

func (b *Bridge) reusableSSHMount(endpoint remoteEndpoint) string {
	root := b.existingSSHMount(endpoint)
	if endpoint.SSHUseRoot {
		if mount := b.remoteMountAt(root); mount == nil || !mount.fullRoot {
			return ""
		}
	}
	return root
}

// canAutoMountSSHOnLogin reports whether an SSH mount can be restored
// non-interactively after Windows sign-in (via OpenSSH key/alias or a saved
// password in Windows Credential Manager).
func (b *Bridge) canAutoMountSSHOnLogin(root string, endpoint remoteEndpoint) bool {
	if endpoint.Kind != "ssh" {
		return false
	}
	if endpoint.SSHHost == "" || endpoint.SSHKey != "" {
		return true
	}
	if b.remoteConnections == nil {
		return false
	}
	_, err := b.remoteConnections.passwordForEndpoint(endpoint)
	return err == nil
}

// restoreSSHMountForWebPublication attempts to remount a persistent SSH/rclone
// drive during Windows sign-in (`--restore-web-publication`) before the
// detached web publication worker starts serving the archive.
func restoreSSHMountForWebPublication(configDir string) {
	raw, err := os.ReadFile(filepath.Join(configDir, "web-publication.json"))
	if err != nil {
		return
	}
	var saved struct {
		Auto    bool   `json:"auto"`
		Resume  bool   `json:"resume"`
		Library string `json:"library"`
	}
	if json.Unmarshal(raw, &saved) != nil || !saved.Auto || !saved.Resume || strings.TrimSpace(saved.Library) == "" {
		return
	}
	library := filepath.Clean(saved.Library)
	if st, statErr := os.Stat(library); statErr == nil && st.IsDir() {
		return
	}
	drive := normalizeMountDrive(strings.TrimSuffix(filepath.VolumeName(library), ":"))
	if drive == "" {
		return
	}

	// Locate matching saved SSH connection (preferred) or last ssh-mounts record.
	var record savedRemoteConnection
	var found bool
	connFile := filepath.Join(configDir, "remote-connections.json")
	if records, readErr := readRemoteConnections(connFile); readErr == nil {
		for _, c := range records {
			if c.Kind != "ssh" {
				continue
			}
			if c.matchesRoot(library) || (c.Drive != "" && strings.EqualFold(c.Drive, drive)) {
				record = c
				found = true
				break
			}
		}
	}
	if !found {
		if recRaw, recErr := os.ReadFile(filepath.Join(configDir, "ssh-mounts", drive+".json")); recErr == nil {
			var rec sshMountRecord
			if json.Unmarshal(recRaw, &rec) == nil && rec.Endpoint.Kind == "ssh" {
				ep := rec.Endpoint
				if ep.Drive == "" {
					ep.Drive = drive
				}
				record = savedRemoteConnection{remoteEndpoint: ep, Root: rec.Root}
				found = true
			}
		}
	}
	if !found {
		return
	}
	if record.Drive == "" {
		record.Drive = drive
	}

	facade, err := takapp.OpenFacade()
	if err != nil {
		log.Printf("web publication ssh mount restore: open facade: %v", err)
		return
	}
	bridge := NewBridge(facade)
	bridge.adoptSSHMounts()
	if st, statErr := os.Stat(library); statErr == nil && st.IsDir() {
		return
	}
	bridge.remoteConnections = newRemoteConnections(bridge)

	// Network interfaces / Tailscale / NAS routes may take several seconds to
	// come up right after Windows login. Retry with bounded backoff.
	backoffs := []time.Duration{0, 3 * time.Second, 6 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second}
	for attempt, wait := range backoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		if st, statErr := os.Stat(library); statErr == nil && st.IsDir() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		var mountErr error
		if record.SSHHost == "" {
			_, _, mountErr = bridge.mountSSH(ctx, record.remoteEndpoint, record.ID, false)
		} else if record.SSHKey != "" && !record.HasSavedPassword {
			_, _, mountErr = bridge.startRemoteMount(ctx, record.remoteEndpoint, ":sftp:", record.ID, false, sshPasswordOptions(record.remoteEndpoint), nil, nil)
		} else {
			password, pwErr := readSSHPassword(bridge.remoteConnections.credentialTarget(record))
			if pwErr != nil {
				cancel()
				log.Printf("web publication ssh mount restore: no saved password for %s: %v", drive, pwErr)
				return
			}
			env, envErr := passwordMountEnv(ctx, record.remoteEndpoint, password)
			if envErr != nil {
				cancel()
				log.Printf("web publication ssh mount restore: build env: %v", envErr)
				return
			}
			_, _, mountErr = bridge.startRemoteMount(ctx, record.remoteEndpoint, ":sftp:", record.ID, false, sshPasswordOptions(record.remoteEndpoint), env, nil)
		}
		cancel()
		if mountErr == nil {
			log.Printf("web publication ssh mount restored on %s: (attempt %d)", drive, attempt+1)
			return
		}
		log.Printf("web publication ssh mount restore attempt %d failed: %v", attempt+1, mountErr)
	}
}

func setSSHMountsWindowsStartup(configDir string, enabled bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enabled {
		if err := key.DeleteValue(sshMountsStartupRegName); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	command := windows.EscapeArg(exe) + " " + sshMountsStartupArg + " " + windows.EscapeArg(configDir)
	if len([]rune(command)) > 260 || strings.ContainsRune(exe, '"') {
		return fmt.Errorf("程序路径太长，无法写入 SSH 开机挂载启动项")
	}
	return key.SetStringValue(sshMountsStartupRegName, command)
}

// restoreSSHMountsOnLogin runs headlessly at Windows sign-in via
// `--restore-ssh-mounts <configDir>` to mount every saved SSH connection that
// has MountOnLogin enabled, completely independent of TAK GUI or Web Publication.
func restoreSSHMountsOnLogin(configDir string) {
	connFile := filepath.Join(configDir, "remote-connections.json")
	records, err := readRemoteConnections(connFile)
	if err != nil {
		log.Printf("ssh mounts login restore: read connections: %v", err)
		return
	}
	var targets []savedRemoteConnection
	for _, rec := range records {
		if rec.Kind == "ssh" && rec.MountOnLogin {
			targets = append(targets, rec)
		}
	}
	if len(targets) == 0 {
		return
	}
	facade, err := takapp.OpenFacade()
	if err != nil {
		log.Printf("ssh mounts login restore: open facade: %v", err)
		return
	}
	bridge := NewBridge(facade)
	bridge.adoptSSHMounts()
	bridge.remoteConnections = newRemoteConnections(bridge)

	var wg sync.WaitGroup
	for _, rec := range targets {
		wg.Add(1)
		go func(record savedRemoteConnection) {
			defer wg.Done()
			restoreOneSSHMountOnLogin(bridge, record)
		}(rec)
	}
	wg.Wait()
}

func restoreOneSSHMountOnLogin(bridge *Bridge, record savedRemoteConnection) {
	drive := normalizeMountDrive(record.Drive)
	if drive == "" {
		drive = normalizeMountDrive(strings.TrimSuffix(filepath.VolumeName(record.Root), ":"))
	}
	if drive != "" {
		record.Drive = drive
	}
	backoffs := []time.Duration{0, 3 * time.Second, 6 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second}
	for attempt, wait := range backoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		if existing := bridge.reusableSSHMount(record.remoteEndpoint); existing != "" {
			return
		}
		if record.Root != "" {
			if st, err := os.Stat(record.Root); err == nil && st.IsDir() {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		var mountErr error
		if record.SSHHost == "" {
			_, _, mountErr = bridge.mountSSH(ctx, record.remoteEndpoint, record.ID, false)
		} else if record.SSHKey != "" && !record.HasSavedPassword {
			_, _, mountErr = bridge.startRemoteMount(ctx, record.remoteEndpoint, ":sftp:", record.ID, false, sshPasswordOptions(record.remoteEndpoint), nil, nil)
		} else {
			password, pwErr := readSSHPassword(bridge.remoteConnections.credentialTarget(record))
			if pwErr != nil {
				cancel()
				log.Printf("ssh mount login restore (%s): missing saved password: %v", record.Label, pwErr)
				return
			}
			env, envErr := passwordMountEnv(ctx, record.remoteEndpoint, password)
			if envErr != nil {
				cancel()
				log.Printf("ssh mount login restore (%s): build env: %v", record.Label, envErr)
				return
			}
			_, _, mountErr = bridge.startRemoteMount(ctx, record.remoteEndpoint, ":sftp:", record.ID, false, sshPasswordOptions(record.remoteEndpoint), env, nil)
		}
		cancel()
		if mountErr == nil {
			log.Printf("ssh mount login restore (%s, drive=%s) succeeded on attempt %d", record.Label, record.Drive, attempt+1)
			return
		}
		log.Printf("ssh mount login restore (%s, drive=%s) attempt %d failed: %v", record.Label, record.Drive, attempt+1, mountErr)
	}
}
