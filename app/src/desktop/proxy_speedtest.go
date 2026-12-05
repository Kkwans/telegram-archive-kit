//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type ProxySpeedtestSample struct {
	ElapsedMs       int64   `json:"elapsedMs"`
	DownloadBps     float64 `json:"downloadBps"`
	UploadBps       float64 `json:"uploadBps"`
	DownloadedBytes int64   `json:"downloadedBytes"`
	UploadedBytes   int64   `json:"uploadedBytes"`
	Phase           string  `json:"phase"` // download | upload
}

type ProxySpeedtestStatusDTO struct {
	Running             bool                   `json:"running"`
	Phase               string                 `json:"phase"` // idle | download | upload | done | stopped | error
	NodeName            string                 `json:"nodeName,omitempty"`
	ProfileName         string                 `json:"profileName,omitempty"`
	MaxDownloadMB       int                    `json:"maxDownloadMB"`
	MaxUploadMB         int                    `json:"maxUploadMB"`
	TestUpload          bool                   `json:"testUpload"`
	Threads             int                    `json:"threads"`
	TargetDownloadBytes int64                  `json:"targetDownloadBytes"`
	TargetUploadBytes   int64                  `json:"targetUploadBytes"`
	DownloadedBytes     int64                  `json:"downloadedBytes"`
	UploadedBytes       int64                  `json:"uploadedBytes"`
	CurrentDownloadBps  float64                `json:"currentDownloadBps"`
	AvgDownloadBps      float64                `json:"avgDownloadBps"`
	PeakDownloadBps     float64                `json:"peakDownloadBps"`
	CurrentUploadBps    float64                `json:"currentUploadBps"`
	AvgUploadBps        float64                `json:"avgUploadBps"`
	PeakUploadBps       float64                `json:"peakUploadBps"`
	ElapsedMs           int64                  `json:"elapsedMs"`
	StartedAt           int64                  `json:"startedAt,omitempty"`
	EndedAt             int64                  `json:"endedAt,omitempty"`
	Error               string                 `json:"error,omitempty"`
	Samples             []ProxySpeedtestSample `json:"samples"`
}

type ProxySpeedtestOptions struct {
	MaxDownloadMB int  `json:"maxDownloadMB"`
	MaxUploadMB   int  `json:"maxUploadMB"`
	TestUpload    bool `json:"testUpload"`
	Threads       int  `json:"threads"`
}

type proxySpeedtestManager struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	status ProxySpeedtestStatusDTO
}

func newProxySpeedtestManager() *proxySpeedtestManager {
	return &proxySpeedtestManager{
		status: ProxySpeedtestStatusDTO{
			Phase:         "idle",
			MaxDownloadMB: 200,
			MaxUploadMB:   30,
			Threads:       4,
			Samples:       []ProxySpeedtestSample{},
		},
	}
}

func (m *proxySpeedtestManager) Status() ProxySpeedtestStatusDTO {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.status
	cp.Samples = append([]ProxySpeedtestSample(nil), m.status.Samples...)
	return cp
}

func (m *proxySpeedtestManager) Stop() ProxySpeedtestStatusDTO {
	m.mu.Lock()
	cancel := m.cancel
	if m.status.Running {
		m.status.Phase = "stopped"
		m.status.Running = false
		m.status.EndedAt = time.Now().UnixMilli()
	}
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return m.Status()
}

func (m *proxySpeedtestManager) Start(proxyURL, profileName, nodeName string, opts ProxySpeedtestOptions) (ProxySpeedtestStatusDTO, error) {
	if proxyURL == "" {
		return m.Status(), errors.New("内置独立代理未运行，请先开启代理开关")
	}
	maxDL := opts.MaxDownloadMB
	if maxDL <= 0 {
		maxDL = 200
	}
	if maxDL < 10 {
		maxDL = 10
	}
	if maxDL > 2048 {
		maxDL = 2048
	}
	maxUL := opts.MaxUploadMB
	if maxUL <= 0 {
		maxUL = 30
	}
	if maxUL < 5 {
		maxUL = 5
	}
	if maxUL > 512 {
		maxUL = 512
	}
	threads := opts.Threads
	if threads <= 0 {
		threads = 4
	}
	if threads > 8 {
		threads = 8
	}

	m.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	targetDL := int64(maxDL) * 1024 * 1024
	targetUL := int64(0)
	if opts.TestUpload {
		targetUL = int64(maxUL) * 1024 * 1024
	}

	m.mu.Lock()
	m.cancel = cancel
	m.status = ProxySpeedtestStatusDTO{
		Running:             true,
		Phase:               "download",
		NodeName:            nodeName,
		ProfileName:         profileName,
		MaxDownloadMB:       maxDL,
		MaxUploadMB:         maxUL,
		TestUpload:          opts.TestUpload,
		Threads:             threads,
		TargetDownloadBytes: targetDL,
		TargetUploadBytes:   targetUL,
		StartedAt:           time.Now().UnixMilli(),
		Samples:             make([]ProxySpeedtestSample, 0, 128),
	}
	m.mu.Unlock()

	go m.run(ctx, cancel, proxyURL, targetDL, targetUL, opts.TestUpload, threads)
	return m.Status(), nil
}

func (m *proxySpeedtestManager) run(
	ctx context.Context,
	cancel context.CancelFunc,
	proxyURL string,
	targetDL int64,
	targetUL int64,
	testUpload bool,
	threads int,
) {
	defer cancel()

	client := proxyAwareHTTPClient(proxyURL, 0)
	defer closeHTTPClient(client)
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.WriteBufferSize = 32 * 1024
		tr.ReadBufferSize = 64 * 1024
		tr.MaxIdleConnsPerHost = max(8, threads*2)
	}
	var dlBytes atomic.Int64
	var ulBytes atomic.Int64
	var phase atomic.Value
	phase.Store("download")

	startTime := time.Now()
	dlStart := startTime
	var ulStart time.Time
	var phaseMu sync.Mutex

	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()

		type rateStamp struct {
			at time.Time
			dl int64
			ul int64
		}
		// 1.0s sliding window (4 × 250ms ticks) + light EMA smoothing eliminates
		// single-RTT TCP burst spikes & false 0 KB/s valleys.
		window := make([]rateStamp, 0, 8)
		window = append(window, rateStamp{at: startTime})
		var smoothDL, smoothUL float64
		var lastPhase string

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				curDL := dlBytes.Load()
				curUL := ulBytes.Load()
				curPhase, _ := phase.Load().(string)
				if curPhase != lastPhase {
					// Reset smoothing window cleanly when transitioning download -> upload
					window = window[:0]
					window = append(window, rateStamp{at: now, dl: curDL, ul: curUL})
					smoothDL = 0
					smoothUL = 0
					lastPhase = curPhase
					continue
				}

				window = append(window, rateStamp{at: now, dl: curDL, ul: curUL})
				cutoff := now.Add(-1000 * time.Millisecond)
				for len(window) > 2 && window[1].at.Before(cutoff) {
					window = window[1:]
				}
				anchor := window[0]
				winSec := now.Sub(anchor.at).Seconds()
				if winSec <= 0.05 {
					continue
				}

				rawDL := float64(curDL-anchor.dl) / winSec
				rawUL := float64(curUL-anchor.ul) / winSec

				if curPhase == "download" {
					if smoothDL <= 0 {
						smoothDL = rawDL
					} else {
						smoothDL = smoothDL*0.35 + rawDL*0.65
					}
					smoothUL = 0
				} else if curPhase == "upload" {
					if smoothUL <= 0 {
						smoothUL = rawUL
					} else {
						smoothUL = smoothUL*0.35 + rawUL*0.65
					}
					smoothDL = 0
				}

				elapsedMs := now.Sub(startTime).Milliseconds()

				phaseMu.Lock()
				dlElapsed := now.Sub(dlStart).Seconds()
				ulElapsed := 0.0
				if !ulStart.IsZero() {
					ulElapsed = now.Sub(ulStart).Seconds()
				}
				phaseMu.Unlock()

				m.mu.Lock()
				if !m.status.Running {
					m.mu.Unlock()
					return
				}
				m.status.Phase = curPhase
				m.status.ElapsedMs = elapsedMs
				m.status.DownloadedBytes = curDL
				m.status.UploadedBytes = curUL
				if curPhase == "download" {
					m.status.CurrentDownloadBps = smoothDL
					m.status.CurrentUploadBps = 0
					if smoothDL > m.status.PeakDownloadBps {
						m.status.PeakDownloadBps = smoothDL
					}
					if dlElapsed > 0.1 {
						m.status.AvgDownloadBps = float64(curDL) / dlElapsed
					}
				} else if curPhase == "upload" {
					m.status.CurrentDownloadBps = 0
					m.status.CurrentUploadBps = smoothUL
					if smoothUL > m.status.PeakUploadBps {
						m.status.PeakUploadBps = smoothUL
					}
					if ulElapsed > 0.1 {
						m.status.AvgUploadBps = float64(curUL) / ulElapsed
					}
				}
				m.status.Samples = append(m.status.Samples, ProxySpeedtestSample{
					ElapsedMs:       elapsedMs,
					DownloadBps:     smoothDL,
					UploadBps:       smoothUL,
					DownloadedBytes: curDL,
					UploadedBytes:   curUL,
					Phase:           curPhase,
				})
				m.mu.Unlock()
			}
		}
	}()

	// Phase 1: Download speedtest
	dlErr := runDownloadPhase(ctx, client, targetDL, threads, &dlBytes)
	dlDuration := time.Since(dlStart).Seconds()
	finalDL := dlBytes.Load()

	m.mu.Lock()
	m.status.DownloadedBytes = finalDL
	if dlDuration > 0.05 && finalDL > 0 {
		m.status.AvgDownloadBps = float64(finalDL) / dlDuration
		if m.status.AvgDownloadBps > m.status.PeakDownloadBps {
			m.status.PeakDownloadBps = m.status.AvgDownloadBps
		}
	}
	m.mu.Unlock()

	var ulErr error
	if dlErr == nil && testUpload && targetUL > 0 && ctx.Err() == nil {
		phaseMu.Lock()
		ulStart = time.Now()
		phaseMu.Unlock()
		phase.Store("upload")

		ulErr = runUploadPhase(ctx, client, targetUL, min(threads, 4), &ulBytes)
		ulDuration := time.Since(ulStart).Seconds()
		finalUL := ulBytes.Load()

		m.mu.Lock()
		m.status.UploadedBytes = finalUL
		if ulDuration > 0.05 && finalUL > 0 {
			m.status.AvgUploadBps = float64(finalUL) / ulDuration
			if m.status.AvgUploadBps > m.status.PeakUploadBps {
				m.status.PeakUploadBps = m.status.AvgUploadBps
			}
		}
		m.mu.Unlock()
	}

	cancel()
	<-samplerDone

	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.CurrentDownloadBps = 0
	m.status.CurrentUploadBps = 0
	m.status.ElapsedMs = time.Since(startTime).Milliseconds()
	m.status.EndedAt = time.Now().UnixMilli()
	if m.status.Phase == "stopped" {
		m.status.Running = false
		return
	}
	m.status.Running = false
	if dlErr != nil && finalDL == 0 {
		m.status.Phase = "error"
		m.status.Error = fmt.Sprintf("下载测速失败：%v", dlErr)
		return
	}
	if ulErr != nil && testUpload && ulBytes.Load() == 0 {
		m.status.Phase = "error"
		m.status.Error = fmt.Sprintf("上传测速失败：%v", ulErr)
		return
	}
	m.status.Phase = "done"
}

func runDownloadPhase(ctx context.Context, client *http.Client, targetBytes int64, threads int, counter *atomic.Int64) error {
	var remaining atomic.Int64
	remaining.Store(targetBytes)

	// Give each thread a long continuous stream (up to 100 MB per request) so
	// download speed never drops to zero mid-test for HTTP reconnects.
	perThread := targetBytes / int64(max(1, threads))
	chunkSize := min(int64(100*1024*1024), max(int64(20*1024*1024), perThread))
	if targetBytes < chunkSize {
		chunkSize = targetBytes
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	var firstErr error
	var errMu sync.Mutex
	setErr := func(err error) {
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}

	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			buf := make([]byte, 64*1024)
			for dlCtx.Err() == nil {
				left := remaining.Load()
				if left <= 0 {
					return
				}
				want := min(chunkSize, left)
				if !remaining.CompareAndSwap(left, left-want) {
					continue
				}
				got, err := downloadOneChunk(dlCtx, client, want, buf, counter, targetBytes, dlCancel)
				if err != nil {
					if dlCtx.Err() != nil {
						return
					}
					// Give back unconsumed budget and try fallback once.
					if want-got > 0 {
						remaining.Add(want - got)
					}
					setErr(err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	if counter.Load() > 0 {
		return nil
	}
	return firstErr
}

func downloadOneChunk(
	ctx context.Context,
	client *http.Client,
	want int64,
	buf []byte,
	counter *atomic.Int64,
	hardCap int64,
	cancelAll context.CancelFunc,
) (int64, error) {
	urls := []string{
		fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", want),
		"https://proof.ovh.net/files/100Mb.dat",
	}
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode/100 != 2 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		var readTotal int64
		for readTotal < want {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				readTotal += int64(n)
				total := counter.Add(int64(n))
				if total >= hardCap {
					cancelAll()
					break
				}
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					break
				}
				resp.Body.Close()
				return readTotal, rerr
			}
		}
		resp.Body.Close()
		if readTotal > 0 {
			return readTotal, nil
		}
	}
	return 0, lastErr
}

type countingZeroReader struct {
	remaining int64
	counter   *atomic.Int64
	hardCap   int64
	cancelAll context.CancelFunc
}

func (r *countingZeroReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	// Cap per-Read slice to 16 KB so counter advances smoothly with socket writes
	// rather than bursting megabytes into OS buffers at once.
	n := int64(len(p))
	if n > 16*1024 {
		n = 16 * 1024
	}
	if n > r.remaining {
		n = r.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = 0x5A
	}
	r.remaining -= n
	total := r.counter.Add(n)
	if total >= r.hardCap {
		r.cancelAll()
	}
	return int(n), nil
}

func runUploadPhase(ctx context.Context, client *http.Client, targetBytes int64, threads int, counter *atomic.Int64) error {
	var remaining atomic.Int64
	remaining.Store(targetBytes)
	// Use larger continuous POST streams (up to 25 MB each) so upload threads do
	// not stall waiting for HTTP 200 every 4 MB (which caused sawtooth 0-drops).
	perThread := targetBytes / int64(max(1, threads))
	chunkSize := min(int64(25*1024*1024), max(int64(8*1024*1024), perThread))
	if targetBytes < chunkSize {
		chunkSize = targetBytes
	}

	ulCtx, ulCancel := context.WithCancel(ctx)
	defer ulCancel()

	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ulCtx.Err() == nil {
				left := remaining.Load()
				if left <= 0 {
					return
				}
				want := min(chunkSize, left)
				if !remaining.CompareAndSwap(left, left-want) {
					continue
				}
				body := &countingZeroReader{
					remaining: want,
					counter:   counter,
					hardCap:   targetBytes,
					cancelAll: ulCancel,
				}
				req, err := http.NewRequestWithContext(ulCtx, http.MethodPost, "https://speed.cloudflare.com/__up", body)
				if err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					return
				}
				req.ContentLength = want
				req.Header.Set("Content-Type", "application/octet-stream")
				req.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
				resp, err := client.Do(req)
				if err != nil {
					if ulCtx.Err() != nil {
						return
					}
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					return
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	if counter.Load() > 0 {
		return nil
	}
	return firstErr
}
