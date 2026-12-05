//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newTailBuffer(max int) *tailBuffer {
	return &tailBuffer{max: max}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return len(p), nil
	}
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return len(p), nil
	}
	if len(b.buf)+len(p) > b.max {
		drop := len(b.buf) + len(p) - b.max
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

type mihomoRunner struct {
	mu             sync.Mutex
	cmd            *exec.Cmd
	job            windows.Handle
	done           chan struct{}
	mixedPort      int
	controllerPort int
	secret         string
	workDir        string
	lastErr        string
	apiTransport   *http.Transport
	apiClient      *http.Client
}

func (r *mihomoRunner) ensureAPIClientLocked() *http.Client {
	if r.apiClient == nil {
		// Reuse one pooled loopback transport with finite IdleConnTimeout.
		// Creating a fresh &http.Transport{Proxy: nil} per call leaks TCP
		// sockets forever because zero IdleConnTimeout disables idle expiry.
		r.apiTransport = &http.Transport{
			Proxy:               nil,
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     30 * time.Second,
		}
		r.apiClient = &http.Client{
			Timeout:   10 * time.Second,
			Transport: r.apiTransport,
		}
	}
	return r.apiClient
}

type mihomoRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

func managedMihomoDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "Programs", "TelegramArchiveKit", "mihomo")
}

func managedMihomoExe() string {
	return filepath.Join(managedMihomoDir(), "mihomo.exe")
}

func findMihomoCore() (string, string) {
	candidates := []string{
		managedMihomoExe(),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "mihomo.exe"))
	}
	if p, err := exec.LookPath("mihomo.exe"); err == nil && p != "" {
		candidates = append(candidates, p)
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			ver := probeMihomoVersion(p)
			if ver != "" {
				return p, ver
			}
		}
	}
	return "", ""
}

func probeMihomoVersion(exePath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := hiddenCommandContext(ctx, exePath, "-v")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return "Mihomo"
}

func importLocalMihomoCore(srcPath string) (string, string, error) {
	srcPath = strings.TrimSpace(srcPath)
	if srcPath == "" {
		return "", "", errors.New("未选择 Mihomo 核心文件")
	}
	st, err := os.Stat(srcPath)
	if err != nil || st.IsDir() {
		return "", "", errors.New("所选 Mihomo 核心文件不存在")
	}
	ver := probeMihomoVersion(srcPath)
	if ver == "" {
		return "", "", errors.New("所选文件不是有效的 Mihomo 可执行核心（-v 验证失败）")
	}
	dir := managedMihomoDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", err
	}
	dst := managedMihomoExe()
	tmp := dst + ".tmp"
	in, err := os.Open(srcPath)
	if err != nil {
		return "", "", err
	}
	out, err := os.Create(tmp)
	if err != nil {
		in.Close()
		return "", "", err
	}
	_, copyErr := io.Copy(out, in)
	in.Close()
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return "", "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", "", closeErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("写入 Mihomo 核心失败（若核心正在运行请先关闭代理开关）：%w", err)
	}
	return dst, ver, nil
}

func installLatestMihomoCore(ctx context.Context, rawProxy string) (string, string, error) {
	client := proxyAwareHTTPClient(rawProxy, 3*time.Minute)
	defer closeHTTPClient(client)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("无法连接 GitHub 获取 Mihomo 最新版本：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", "", fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	var rel mihomoRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", fmt.Errorf("解析 Mihomo 发布清单失败：%w", err)
	}
	arch := "amd64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	} else if runtime.GOARCH == "386" {
		arch = "386"
	}
	var assetName, assetURL, assetDigest, sumsURL string
	// Prefer -compatible- on amd64 for broadest CPU instruction compatibility.
	preferredPrefix := "mihomo-windows-" + arch + "-compatible-"
	fallbackPrefix := "mihomo-windows-" + arch + "-v"
	for _, a := range rel.Assets {
		low := strings.ToLower(a.Name)
		if low == "sha256sums.txt" || strings.Contains(low, "sha256") {
			sumsURL = a.BrowserDownloadURL
		}
		if !strings.HasSuffix(low, ".zip") || strings.Contains(low, "go120") || strings.Contains(low, "go122") || strings.Contains(low, "alpha") {
			continue
		}
		if strings.HasPrefix(low, preferredPrefix) {
			assetName, assetURL, assetDigest = a.Name, a.BrowserDownloadURL, a.Digest
			break
		}
		if assetURL == "" && strings.HasPrefix(low, fallbackPrefix) {
			assetName, assetURL, assetDigest = a.Name, a.BrowserDownloadURL, a.Digest
		}
	}
	if assetURL == "" {
		return "", "", fmt.Errorf("在 Mihomo %s 中未找到 Windows %s 安装包", rel.TagName, arch)
	}

	wantSHA := ""
	if strings.HasPrefix(strings.ToLower(assetDigest), "sha256:") {
		wantSHA = strings.TrimSpace(assetDigest[7:])
	} else if sumsURL != "" {
		if sreq, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil); err == nil {
			sreq.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
			if sresp, err := client.Do(sreq); err == nil {
				body, _ := io.ReadAll(io.LimitReader(sresp.Body, 512*1024))
				sresp.Body.Close()
				for _, line := range strings.Split(string(body), "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && strings.EqualFold(strings.TrimPrefix(fields[1], "*"), assetName) && len(fields[0]) == 64 {
						wantSHA = strings.ToLower(fields[0])
						break
					}
				}
			}
		}
	}

	tmp, err := os.CreateTemp("", "tak-mihomo-*.zip")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	dreq, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		tmp.Close()
		return "", "", err
	}
	dreq.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
	dresp, err := client.Do(dreq)
	if err != nil {
		tmp.Close()
		return "", "", fmt.Errorf("下载 Mihomo 安装包失败：%w", err)
	}
	defer dresp.Body.Close()
	if dresp.StatusCode/100 != 2 {
		tmp.Close()
		return "", "", fmt.Errorf("下载 Mihomo 失败：HTTP %d", dresp.StatusCode)
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), dresp.Body); err != nil {
		tmp.Close()
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	if wantSHA != "" {
		gotSHA := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(gotSHA, wantSHA) {
			return "", "", errors.New("Mihomo 安装包 SHA-256 校验失败")
		}
	}

	zr, err := zip.OpenReader(tmpPath)
	if err != nil {
		return "", "", err
	}
	defer zr.Close()
	var exeEntry *zip.File
	for _, f := range zr.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".exe") {
			exeEntry = f
			break
		}
	}
	if exeEntry == nil {
		return "", "", errors.New("Mihomo 压缩包内未找到可执行文件")
	}
	dir := managedMihomoDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", err
	}
	dst := managedMihomoExe()
	stage := dst + ".tmp"
	rc, err := exeEntry.Open()
	if err != nil {
		return "", "", err
	}
	out, err := os.Create(stage)
	if err != nil {
		rc.Close()
		return "", "", err
	}
	_, copyErr := io.Copy(out, rc)
	rc.Close()
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(stage)
		if copyErr != nil {
			return "", "", copyErr
		}
		return "", "", closeErr
	}
	if err := os.Rename(stage, dst); err != nil {
		_ = os.Remove(stage)
		return "", "", err
	}
	ver := probeMihomoVersion(dst)
	if ver == "" {
		ver = rel.TagName
	}
	return dst, ver, nil
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func randomHexToken(bytesLen int) string {
	buf := make([]byte, bytesLen)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (r *mihomoRunner) Start(ctx context.Context, exePath, workDir string, rawYAML []byte, opts mihomoRuntimeOptions) (int, error) {
	r.Stop()

	mixedPort, err := allocateLoopbackPort()
	if err != nil {
		return 0, fmt.Errorf("分配本地代理端口失败：%w", err)
	}
	ctrlPort, err := allocateLoopbackPort()
	if err != nil {
		return 0, fmt.Errorf("分配代理控制端口失败：%w", err)
	}
	secret := randomHexToken(16)
	opts.MixedPort = mixedPort
	opts.ControllerPort = ctrlPort
	opts.Secret = secret
	runtimeBytes, err := buildMihomoRuntimeConfig(rawYAML, opts)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return 0, err
	}
	cfgPath := filepath.Join(workDir, "runtime-config.yaml")
	if err := os.WriteFile(cfgPath, runtimeBytes, 0600); err != nil {
		return 0, err
	}

	stderrBuf := newTailBuffer(16 * 1024)
	cmd := hiddenCommand(exePath, "-d", workDir, "-f", cfgPath)
	cmd.Stderr = stderrBuf
	cmd.Stdout = stderrBuf
	job, err := startManagedChildProcess(cmd)
	if err != nil {
		return 0, fmt.Errorf("启动 Mihomo 核心失败：%w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	r.mu.Lock()
	r.cmd = cmd
	r.job = job
	r.done = done
	r.mixedPort = mixedPort
	r.controllerPort = ctrlPort
	r.secret = secret
	r.workDir = workDir
	r.lastErr = ""
	r.mu.Unlock()

	// Wait up to 6 seconds for controller /version endpoint to come up.
	waitCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			msg := strings.TrimSpace(stderrBuf.String())
			if len(msg) > 360 {
				msg = msg[len(msg)-360:]
			}
			r.Stop()
			if msg == "" {
				return 0, errors.New("Mihomo 核心启动后异常退出，请检查订阅配置或核心文件")
			}
			return 0, fmt.Errorf("Mihomo 核心启动失败：%s", msg)
		case <-waitCtx.Done():
			r.Stop()
			return 0, errors.New("等待 Mihomo 核心就绪超时")
		case <-tick.C:
			if _, err := r.apiRequest(waitCtx, http.MethodGet, "/version", nil); err == nil {
				return mixedPort, nil
			}
		}
	}
}

func (r *mihomoRunner) Stop() {
	r.mu.Lock()
	job := r.job
	done := r.done
	apiTransport := r.apiTransport
	r.job = 0
	r.cmd = nil
	r.done = nil
	r.mixedPort = 0
	r.controllerPort = 0
	r.secret = ""
	r.mu.Unlock()

	if apiTransport != nil {
		apiTransport.CloseIdleConnections()
	}
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (r *mihomoRunner) Running() (bool, int) {
	r.mu.Lock()
	done := r.done
	port := r.mixedPort
	r.mu.Unlock()
	if done == nil || port <= 0 {
		return false, 0
	}
	select {
	case <-done:
		return false, 0
	default:
		return true, port
	}
}

func (r *mihomoRunner) apiRequest(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	r.mu.Lock()
	ctrlPort := r.controllerPort
	secret := r.secret
	client := r.ensureAPIClientLocked()
	r.mu.Unlock()
	if ctrlPort <= 0 {
		return nil, errors.New("内置代理未运行")
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d%s", ctrlPort, path)
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("Mihomo API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func proxyAwareHTTPClient(rawProxy string, timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 16
	transport.MaxIdleConnsPerHost = 8
	transport.IdleConnTimeout = 30 * time.Second
	rawProxy = strings.TrimSpace(rawProxy)
	if rawProxy != "" {
		if !strings.Contains(rawProxy, "://") {
			rawProxy = "http://" + rawProxy
		}
		if u, err := url.Parse(rawProxy); err == nil && u.Host != "" {
			transport.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func closeHTTPClient(client *http.Client) {
	if client == nil {
		return
	}
	if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
		tr.CloseIdleConnections()
	}
}
