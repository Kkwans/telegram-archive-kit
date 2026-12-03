//go:build windows

package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"telegramarchivekit/internal/platform"
)

const (
	trafficRealtimeCapSeconds = 7200 // 2 hours @ 1s resolution
	trafficHistoryRetention   = 365 * 24 * time.Hour
	trafficMinuteRetention    = 7 * 24 * time.Hour
)

var (
	reMultCN   = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*倍`)
	reMultPre  = regexp.MustCompile(`(?i)(?:^|[\s|/\-_([【（])[x×]\s*(\d+(?:\.\d+)?)(?:$|[\s|/\-_)\]】）])`)
	reMultPost = regexp.MustCompile(`(?i)(?:^|[\s|/\-_([【（])(\d+(?:\.\d+)?)\s*[x×](?:$|[\s|/\-_)\]】）])`)
)

func extractNodeMultiplier(name string) float64 {
	if strings.TrimSpace(name) == "" {
		return 1.0
	}
	for _, re := range []*regexp.Regexp{reMultCN, reMultPre, reMultPost} {
		m := re.FindStringSubmatch(name)
		if len(m) >= 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 && v <= 100 {
				return math.Round(v*1000) / 1000
			}
		}
	}
	return 1.0
}

type TrafficRealtimePoint struct {
	TS         int64   `json:"ts"` // unix seconds
	UpBps      float64 `json:"upBps"`
	DownBps    float64 `json:"downBps"`
	NodeName   string  `json:"nodeName,omitempty"`
	Multiplier float64 `json:"multiplier"`
}

type TrafficRealtimeDTO struct {
	WindowSeconds int                    `json:"windowSeconds"`
	CurrentUpBps  float64                `json:"currentUpBps"`
	CurrentDownBps float64               `json:"currentDownBps"`
	PeakUpBps     float64                `json:"peakUpBps"`
	PeakDownBps   float64                `json:"peakDownBps"`
	WindowRawUp   int64                  `json:"windowRawUp"`
	WindowRawDown int64                  `json:"windowRawDown"`
	WindowBilled  int64                  `json:"windowBilled"`
	ActiveNode    string                 `json:"activeNode,omitempty"`
	ActiveMult    float64                `json:"activeMultiplier"`
	Points        []TrafficRealtimePoint `json:"points"`
}

type trafficBucketRecord struct {
	BucketTS    int64   `json:"bucketTs"` // unix seconds (floored to minute or hour)
	Granularity string  `json:"g"`        // "m" (minute) | "h" (hour)
	ProfileID   string  `json:"profileId"`
	ProfileName string  `json:"profileName"`
	GroupName   string  `json:"groupName"`
	NodeName    string  `json:"nodeName"`
	Multiplier  float64 `json:"multiplier"`
	RawUp       int64   `json:"rawUp"`
	RawDown     int64   `json:"rawDown"`
	BilledUp    int64   `json:"billedUp"`
	BilledDown  int64   `json:"billedDown"`
}

type trafficDiskLedger struct {
	Version int                   `json:"version"`
	Records []trafficBucketRecord `json:"records"`
}

type TrafficTrendPoint struct {
	TS      int64  `json:"ts"`
	Label   string `json:"label"`
	RawUp   int64  `json:"rawUp"`
	RawDown int64  `json:"rawDown"`
	Raw     int64  `json:"raw"`
	Billed  int64  `json:"billed"`
}

type TrafficProfileStat struct {
	ProfileID   string  `json:"profileId"`
	ProfileName string  `json:"profileName"`
	RawUp       int64   `json:"rawUp"`
	RawDown     int64   `json:"rawDown"`
	RawTotal    int64   `json:"rawTotal"`
	BilledTotal int64   `json:"billedTotal"`
	NodeCount   int     `json:"nodeCount"`
	SharePct    float64 `json:"sharePct"`
}

type TrafficGroupStat struct {
	GroupName   string  `json:"groupName"`
	ProfileName string  `json:"profileName"`
	RawUp       int64   `json:"rawUp"`
	RawDown     int64   `json:"rawDown"`
	RawTotal    int64   `json:"rawTotal"`
	BilledTotal int64   `json:"billedTotal"`
	NodeCount   int     `json:"nodeCount"`
	SharePct    float64 `json:"sharePct"`
}

type TrafficNodeStat struct {
	NodeName    string  `json:"nodeName"`
	ProfileID   string  `json:"profileId"`
	ProfileName string  `json:"profileName"`
	GroupName   string  `json:"groupName"`
	Multiplier  float64 `json:"multiplier"`
	RawUp       int64   `json:"rawUp"`
	RawDown     int64   `json:"rawDown"`
	RawTotal    int64   `json:"rawTotal"`
	BilledUp    int64   `json:"billedUp"`
	BilledDown  int64   `json:"billedDown"`
	BilledTotal int64   `json:"billedTotal"`
	SharePct    float64 `json:"sharePct"`
	LastSeen    int64   `json:"lastSeen"`
}

type TrafficSummaryQuery struct {
	Preset    string `json:"preset"` // today | 7d | 30d | all | custom
	StartTs   int64  `json:"startTs"`
	EndTs     int64  `json:"endTs"`
	ProfileID string `json:"profileId"`
	GroupName string `json:"groupName"`
}

type TrafficSummaryDTO struct {
	Preset         string               `json:"preset"`
	StartTs        int64                `json:"startTs"`
	EndTs          int64                `json:"endTs"`
	RawUp          int64                `json:"rawUp"`
	RawDown        int64                `json:"rawDown"`
	RawTotal       int64                `json:"rawTotal"`
	BilledUp       int64                `json:"billedUp"`
	BilledDown     int64                `json:"billedDown"`
	BilledTotal    int64                `json:"billedTotal"`
	SavedBytes     int64                `json:"savedBytes"`
	AvgMultiplier  float64              `json:"avgMultiplier"`
	ActiveProfiles int                  `json:"activeProfiles"`
	ActiveNodes    int                  `json:"activeNodes"`
	TopNode        string               `json:"topNode,omitempty"`
	TopNodeShare   float64              `json:"topNodeShare,omitempty"`
	Trend          []TrafficTrendPoint  `json:"trend"`
	ByProfile      []TrafficProfileStat `json:"byProfile"`
	ByGroup        []TrafficGroupStat   `json:"byGroup"`
	ByNode         []TrafficNodeStat    `json:"byNode"`
	Profiles       []string             `json:"profiles"`
	Groups         []string             `json:"groups"`
}

type proxyTrafficMonitor struct {
	path    string
	service *ProxyService

	stopOnce sync.Once
	stopCh   chan struct{}

	mu           sync.Mutex
	ring         []TrafficRealtimePoint
	records      map[string]*trafficBucketRecord
	dirty        bool
	lastTotalUp  int64
	lastTotalDn  int64
	hasLastTotal bool
	prevConns    map[string][2]int64 // connID -> [up, down]
}

type mihomoConnectionsResp struct {
	DownloadTotal int64 `json:"downloadTotal"`
	UploadTotal   int64 `json:"uploadTotal"`
	Connections   []struct {
		ID       string   `json:"id"`
		Upload   int64    `json:"upload"`
		Download int64    `json:"download"`
		Chains   []string `json:"chains"`
	} `json:"connections"`
}

func newProxyTrafficMonitor(configDir string, service *ProxyService) *proxyTrafficMonitor {
	m := &proxyTrafficMonitor{
		path:      filepath.Join(configDir, "proxy-traffic-history.json"),
		service:   service,
		stopCh:    make(chan struct{}),
		ring:      make([]TrafficRealtimePoint, 0, 600),
		records:   make(map[string]*trafficBucketRecord),
		prevConns: make(map[string][2]int64),
	}
	m.load()
	go m.loop()
	return m
}

func trafficRecordKey(bucketTS int64, gran, profileID, groupName, nodeName string) string {
	return strconv.FormatInt(bucketTS, 10) + "|" + gran + "|" + profileID + "|" + groupName + "|" + nodeName
}

func (m *proxyTrafficMonitor) load() {
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var disk trafficDiskLedger
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	now := time.Now()
	cutoff := now.Add(-trafficHistoryRetention).Unix()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range disk.Records {
		if r.BucketTS < cutoff || (r.RawUp <= 0 && r.RawDown <= 0) {
			continue
		}
		if r.Multiplier <= 0 {
			r.Multiplier = extractNodeMultiplier(r.NodeName)
		}
		if r.Granularity == "" {
			r.Granularity = "m"
		}
		cp := r
		key := trafficRecordKey(cp.BucketTS, cp.Granularity, cp.ProfileID, cp.GroupName, cp.NodeName)
		m.records[key] = &cp
	}
	m.compactLocked(now)
}

func (m *proxyTrafficMonitor) compactLocked(now time.Time) {
	cutoff := now.Add(-trafficHistoryRetention).Unix()
	minuteCutoff := now.Add(-trafficMinuteRetention).Unix()
	for k, r := range m.records {
		if r.BucketTS < cutoff {
			delete(m.records, k)
			m.dirty = true
			continue
		}
		if r.Granularity == "m" && r.BucketTS < minuteCutoff {
			hourTS := (r.BucketTS / 3600) * 3600
			hKey := trafficRecordKey(hourTS, "h", r.ProfileID, r.GroupName, r.NodeName)
			if existing, ok := m.records[hKey]; ok {
				existing.RawUp += r.RawUp
				existing.RawDown += r.RawDown
				existing.BilledUp += r.BilledUp
				existing.BilledDown += r.BilledDown
			} else {
				cp := *r
				cp.BucketTS = hourTS
				cp.Granularity = "h"
				m.records[hKey] = &cp
			}
			delete(m.records, k)
			m.dirty = true
		}
	}
}

func (m *proxyTrafficMonitor) save() {
	m.mu.Lock()
	if !m.dirty {
		m.mu.Unlock()
		return
	}
	m.compactLocked(time.Now())
	list := make([]trafficBucketRecord, 0, len(m.records))
	for _, r := range m.records {
		list = append(list, *r)
	}
	m.dirty = false
	m.mu.Unlock()

	sort.Slice(list, func(i, j int) bool {
		if list[i].BucketTS != list[j].BucketTS {
			return list[i].BucketTS < list[j].BucketTS
		}
		return list[i].NodeName < list[j].NodeName
	})
	data, err := json.Marshal(trafficDiskLedger{Version: 1, Records: list})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.path), 0700)
	_ = platform.AtomicWriteFile(m.path, data, 0600)
}

func (m *proxyTrafficMonitor) Close() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.save()
}

func (m *proxyTrafficMonitor) ResetCounters() {
	m.mu.Lock()
	m.hasLastTotal = false
	m.lastTotalUp = 0
	m.lastTotalDn = 0
	m.prevConns = make(map[string][2]int64)
	m.mu.Unlock()
}

func (m *proxyTrafficMonitor) LatestRates() (float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.ring) == 0 {
		return 0, 0
	}
	last := m.ring[len(m.ring)-1]
	if time.Now().Unix()-last.TS > 5 {
		return 0, 0
	}
	return last.UpBps, last.DownBps
}

func (m *proxyTrafficMonitor) ClearHistory() {
	m.mu.Lock()
	m.records = make(map[string]*trafficBucketRecord)
	m.ring = m.ring[:0]
	m.dirty = true
	m.mu.Unlock()
	m.save()
}

func (m *proxyTrafficMonitor) loop() {
	sampleTick := time.NewTicker(time.Second)
	saveTick := time.NewTicker(30 * time.Second)
	defer sampleTick.Stop()
	defer saveTick.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-sampleTick.C:
			m.sampleOnce()
		case <-saveTick.C:
			m.save()
		}
	}
}

func (m *proxyTrafficMonitor) sampleOnce() {
	now := time.Now()
	nowSec := now.Unix()

	running, _ := m.service.runner.Running()
	if !running {
		m.mu.Lock()
		m.hasLastTotal = false
		m.prevConns = make(map[string][2]int64)
		m.appendRingLocked(TrafficRealtimePoint{TS: nowSec, Multiplier: 1})
		m.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	data, err := m.service.runner.apiRequest(ctx, http.MethodGet, "/connections", nil)
	cancel()
	if err != nil {
		return
	}
	var resp mihomoConnectionsResp
	if json.Unmarshal(data, &resp) != nil {
		return
	}

	m.service.mu.Lock()
	profileID, profileName, groupName, effNode := "", "", "", m.service.effectiveNode
	if p := m.service.activeProfileLocked(); p != nil {
		profileID = p.ID
		profileName = p.Name
		groupName = p.SelectedGroup
		if effNode == "" {
			effNode = p.SelectedNode
		}
	}
	m.service.mu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	var deltaUp, deltaDn int64
	if m.hasLastTotal && resp.UploadTotal >= m.lastTotalUp && resp.DownloadTotal >= m.lastTotalDn {
		deltaUp = resp.UploadTotal - m.lastTotalUp
		deltaDn = resp.DownloadTotal - m.lastTotalDn
	}
	m.lastTotalUp = resp.UploadTotal
	m.lastTotalDn = resp.DownloadTotal
	m.hasLastTotal = true

	// Attribute deltas per node from active connections when available.
	perNodeUp := map[string]int64{}
	perNodeDn := map[string]int64{}
	var attrUp, attrDn int64
	nextConns := make(map[string][2]int64, len(resp.Connections))
	for _, c := range resp.Connections {
		nextConns[c.ID] = [2]int64{c.Upload, c.Download}
		prev := m.prevConns[c.ID]
		du := c.Upload - prev[0]
		dd := c.Download - prev[1]
		if du < 0 {
			du = 0
		}
		if dd < 0 {
			dd = 0
		}
		if du == 0 && dd == 0 {
			continue
		}
		node := effNode
		if len(c.Chains) > 0 && strings.TrimSpace(c.Chains[0]) != "" && !isBuiltInPseudoNode(c.Chains[0]) {
			node = strings.TrimSpace(c.Chains[0])
		}
		if node == "" {
			node = "默认节点"
		}
		perNodeUp[node] += du
		perNodeDn[node] += dd
		attrUp += du
		attrDn += dd
	}
	m.prevConns = nextConns

	// Any residual delta from short-lived connections that closed between 1s ticks
	// goes to the current active effective node.
	fallbackNode := effNode
	if fallbackNode == "" {
		fallbackNode = "默认节点"
	}
	if remUp := deltaUp - attrUp; remUp > 0 {
		perNodeUp[fallbackNode] += remUp
	}
	if remDn := deltaDn - attrDn; remDn > 0 {
		perNodeDn[fallbackNode] += remDn
	}

	// Pick dominant node for this second's realtime point.
	domNode := fallbackNode
	var domTotal int64
	for node, dn := range perNodeDn {
		tot := dn + perNodeUp[node]
		if tot > domTotal {
			domTotal = tot
			domNode = node
		}
	}
	domMult := extractNodeMultiplier(domNode)
	m.appendRingLocked(TrafficRealtimePoint{
		TS:         nowSec,
		UpBps:      float64(deltaUp),
		DownBps:    float64(deltaDn),
		NodeName:   domNode,
		Multiplier: domMult,
	})

	if deltaUp > 0 || deltaDn > 0 {
		minuteTS := (nowSec / 60) * 60
		nodes := map[string]bool{}
		for n := range perNodeUp {
			nodes[n] = true
		}
		for n := range perNodeDn {
			nodes[n] = true
		}
		for node := range nodes {
			u := perNodeUp[node]
			d := perNodeDn[node]
			if u <= 0 && d <= 0 {
				continue
			}
			mult := extractNodeMultiplier(node)
			bUp := int64(math.Round(float64(u) * mult))
			bDn := int64(math.Round(float64(d) * mult))
			gName := groupName
			if gName == "" {
				gName = "默认分组"
			}
			pName := profileName
			if pName == "" {
				pName = "未命名配置"
			}
			key := trafficRecordKey(minuteTS, "m", profileID, gName, node)
			rec, ok := m.records[key]
			if !ok {
				rec = &trafficBucketRecord{
					BucketTS:    minuteTS,
					Granularity: "m",
					ProfileID:   profileID,
					ProfileName: pName,
					GroupName:   gName,
					NodeName:    node,
					Multiplier:  mult,
				}
				m.records[key] = rec
			}
			rec.RawUp += u
			rec.RawDown += d
			rec.BilledUp += bUp
			rec.BilledDown += bDn
			m.dirty = true
		}
	}
}

func (m *proxyTrafficMonitor) appendRingLocked(pt TrafficRealtimePoint) {
	if len(m.ring) >= trafficRealtimeCapSeconds {
		copy(m.ring, m.ring[len(m.ring)-trafficRealtimeCapSeconds+1:])
		m.ring = m.ring[:trafficRealtimeCapSeconds-1]
	}
	m.ring = append(m.ring, pt)
}

func (m *proxyTrafficMonitor) Realtime(windowSec int) TrafficRealtimeDTO {
	if windowSec < 60 {
		windowSec = 300
	}
	if windowSec > trafficRealtimeCapSeconds {
		windowSec = trafficRealtimeCapSeconds
	}
	nowSec := time.Now().Unix()
	cutoff := nowSec - int64(windowSec)

	m.service.mu.Lock()
	effNode := m.service.effectiveNode
	if effNode == "" {
		if p := m.service.activeProfileLocked(); p != nil {
			effNode = p.SelectedNode
		}
	}
	m.service.mu.Unlock()

	m.mu.Lock()
	raw := make([]TrafficRealtimePoint, 0, min(len(m.ring), windowSec))
	for _, pt := range m.ring {
		if pt.TS >= cutoff {
			raw = append(raw, pt)
		}
	}
	m.mu.Unlock()

	out := TrafficRealtimeDTO{
		WindowSeconds: windowSec,
		ActiveNode:    effNode,
		ActiveMult:    extractNodeMultiplier(effNode),
		Points:        []TrafficRealtimePoint{},
	}
	if len(raw) == 0 {
		return out
	}

	last := raw[len(raw)-1]
	out.CurrentUpBps = last.UpBps
	out.CurrentDownBps = last.DownBps
	for _, pt := range raw {
		if pt.UpBps > out.PeakUpBps {
			out.PeakUpBps = pt.UpBps
		}
		if pt.DownBps > out.PeakDownBps {
			out.PeakDownBps = pt.DownBps
		}
		out.WindowRawUp += int64(pt.UpBps)
		out.WindowRawDown += int64(pt.DownBps)
		mult := pt.Multiplier
		if mult <= 0 {
			mult = 1
		}
		out.WindowBilled += int64(math.Round((pt.UpBps + pt.DownBps) * mult))
	}

	// Downsample into <= 180 points for crisp SVG rendering on longer windows.
	const maxPoints = 180
	if len(raw) <= maxPoints {
		out.Points = raw
		return out
	}
	step := float64(len(raw)) / float64(maxPoints)
	out.Points = make([]TrafficRealtimePoint, 0, maxPoints)
	for i := 0; i < maxPoints; i++ {
		sIdx := int(math.Floor(float64(i) * step))
		eIdx := int(math.Floor(float64(i+1) * step))
		if eIdx <= sIdx {
			eIdx = sIdx + 1
		}
		if eIdx > len(raw) {
			eIdx = len(raw)
		}
		var sumUp, sumDn float64
		count := float64(eIdx - sIdx)
		rep := raw[eIdx-1]
		for j := sIdx; j < eIdx; j++ {
			sumUp += raw[j].UpBps
			sumDn += raw[j].DownBps
		}
		out.Points = append(out.Points, TrafficRealtimePoint{
			TS:         rep.TS,
			UpBps:      sumUp / count,
			DownBps:    sumDn / count,
			NodeName:   rep.NodeName,
			Multiplier: rep.Multiplier,
		})
	}
	return out
}

func (m *proxyTrafficMonitor) Summary(q TrafficSummaryQuery) TrafficSummaryDTO {
	now := time.Now()
	preset := strings.ToLower(strings.TrimSpace(q.Preset))
	if preset == "" {
		preset = "today"
	}
	var startTS, endTS int64
	endTS = now.Unix()
	switch preset {
	case "today":
		y, mo, d := now.Date()
		startTS = time.Date(y, mo, d, 0, 0, 0, 0, now.Location()).Unix()
	case "7d":
		startTS = now.AddDate(0, 0, -7).Unix()
	case "30d":
		startTS = now.AddDate(0, 0, -30).Unix()
	case "all":
		startTS = 0
	case "custom":
		startTS = q.StartTs
		if q.EndTs > 0 {
			endTS = q.EndTs
		}
		if startTS > endTS {
			startTS, endTS = endTS, startTS
		}
	default:
		preset = "today"
		y, mo, d := now.Date()
		startTS = time.Date(y, mo, d, 0, 0, 0, 0, now.Location()).Unix()
	}

	m.mu.Lock()
	allRecs := make([]trafficBucketRecord, 0, len(m.records))
	for _, r := range m.records {
		allRecs = append(allRecs, *r)
	}
	m.mu.Unlock()

	profileNamesSet := map[string]bool{}
	groupNamesSet := map[string]bool{}

	byProfile := map[string]*TrafficProfileStat{}
	profileNodes := map[string]map[string]bool{}
	byGroup := map[string]*TrafficGroupStat{}
	groupNodes := map[string]map[string]bool{}
	byNode := map[string]*TrafficNodeStat{}

	// Choose trend granularity: hourly if span <= 48h, otherwise daily.
	span := endTS - startTS
	hourly := preset == "today" || (startTS > 0 && span <= 48*3600)
	trendMap := map[int64]*TrafficTrendPoint{}

	out := TrafficSummaryDTO{
		Preset:    preset,
		StartTs:   startTS,
		EndTs:     endTS,
		Trend:     []TrafficTrendPoint{},
		ByProfile: []TrafficProfileStat{},
		ByGroup:   []TrafficGroupStat{},
		ByNode:    []TrafficNodeStat{},
		Profiles:  []string{},
		Groups:    []string{},
	}

	for _, r := range allRecs {
		if r.BucketTS < startTS || (endTS > 0 && r.BucketTS > endTS) {
			continue
		}
		if r.ProfileName != "" {
			profileNamesSet[r.ProfileName] = true
		}
		if r.GroupName != "" {
			groupNamesSet[r.GroupName] = true
		}
		if q.ProfileID != "" && r.ProfileID != q.ProfileID && r.ProfileName != q.ProfileID {
			continue
		}
		if q.GroupName != "" && r.GroupName != q.GroupName {
			continue
		}

		rawTot := r.RawUp + r.RawDown
		billedTot := r.BilledUp + r.BilledDown
		out.RawUp += r.RawUp
		out.RawDown += r.RawDown
		out.RawTotal += rawTot
		out.BilledUp += r.BilledUp
		out.BilledDown += r.BilledDown
		out.BilledTotal += billedTot

		// Trend bucket
		var tKey int64
		var tLabel string
		tm := time.Unix(r.BucketTS, 0).In(now.Location())
		if hourly {
			tKey = time.Date(tm.Year(), tm.Month(), tm.Day(), tm.Hour(), 0, 0, 0, now.Location()).Unix()
			tLabel = tm.Format("15:00")
		} else {
			tKey = time.Date(tm.Year(), tm.Month(), tm.Day(), 0, 0, 0, 0, now.Location()).Unix()
			tLabel = tm.Format("01-02")
		}
		tp := trendMap[tKey]
		if tp == nil {
			tp = &TrafficTrendPoint{TS: tKey, Label: tLabel}
			trendMap[tKey] = tp
		}
		tp.RawUp += r.RawUp
		tp.RawDown += r.RawDown
		tp.Raw += rawTot
		tp.Billed += billedTot

		// Profile aggregation
		pKey := r.ProfileName
		if pKey == "" {
			pKey = "未命名配置"
		}
		ps := byProfile[pKey]
		if ps == nil {
			ps = &TrafficProfileStat{ProfileID: r.ProfileID, ProfileName: pKey}
			byProfile[pKey] = ps
			profileNodes[pKey] = map[string]bool{}
		}
		ps.RawUp += r.RawUp
		ps.RawDown += r.RawDown
		ps.RawTotal += rawTot
		ps.BilledTotal += billedTot
		profileNodes[pKey][r.NodeName] = true

		// Group aggregation
		gKey := r.GroupName
		if gKey == "" {
			gKey = "默认分组"
		}
		gs := byGroup[gKey+"|"+pKey]
		if gs == nil {
			gs = &TrafficGroupStat{GroupName: gKey, ProfileName: pKey}
			byGroup[gKey+"|"+pKey] = gs
			groupNodes[gKey+"|"+pKey] = map[string]bool{}
		}
		gs.RawUp += r.RawUp
		gs.RawDown += r.RawDown
		gs.RawTotal += rawTot
		gs.BilledTotal += billedTot
		groupNodes[gKey+"|"+pKey][r.NodeName] = true

		// Node aggregation
		nKey := r.NodeName + "|" + pKey
		ns := byNode[nKey]
		if ns == nil {
			ns = &TrafficNodeStat{
				NodeName:    r.NodeName,
				ProfileID:   r.ProfileID,
				ProfileName: pKey,
				GroupName:   gKey,
				Multiplier:  r.Multiplier,
			}
			byNode[nKey] = ns
		}
		ns.RawUp += r.RawUp
		ns.RawDown += r.RawDown
		ns.RawTotal += rawTot
		ns.BilledUp += r.BilledUp
		ns.BilledDown += r.BilledDown
		ns.BilledTotal += billedTot
		if r.BucketTS > ns.LastSeen {
			ns.LastSeen = r.BucketTS
		}
	}

	if out.RawTotal > 0 {
		out.AvgMultiplier = math.Round((float64(out.BilledTotal)/float64(out.RawTotal))*1000) / 1000
		if out.RawTotal > out.BilledTotal {
			out.SavedBytes = out.RawTotal - out.BilledTotal
		}
	} else {
		out.AvgMultiplier = 1
	}

	for pName := range profileNamesSet {
		out.Profiles = append(out.Profiles, pName)
	}
	sort.Strings(out.Profiles)
	for gName := range groupNamesSet {
		out.Groups = append(out.Groups, gName)
	}
	sort.Strings(out.Groups)

	for k, ps := range byProfile {
		ps.NodeCount = len(profileNodes[k])
		if out.RawTotal > 0 {
			ps.SharePct = math.Round((float64(ps.RawTotal)*1000)/float64(out.RawTotal)) / 10
		}
		out.ByProfile = append(out.ByProfile, *ps)
	}
	sort.Slice(out.ByProfile, func(i, j int) bool { return out.ByProfile[i].RawTotal > out.ByProfile[j].RawTotal })

	for k, gs := range byGroup {
		gs.NodeCount = len(groupNodes[k])
		if out.RawTotal > 0 {
			gs.SharePct = math.Round((float64(gs.RawTotal)*1000)/float64(out.RawTotal)) / 10
		}
		out.ByGroup = append(out.ByGroup, *gs)
	}
	sort.Slice(out.ByGroup, func(i, j int) bool { return out.ByGroup[i].RawTotal > out.ByGroup[j].RawTotal })

	for _, ns := range byNode {
		if out.RawTotal > 0 {
			ns.SharePct = math.Round((float64(ns.RawTotal)*1000)/float64(out.RawTotal)) / 10
		}
		out.ByNode = append(out.ByNode, *ns)
	}
	sort.Slice(out.ByNode, func(i, j int) bool { return out.ByNode[i].RawTotal > out.ByNode[j].RawTotal })

	out.ActiveProfiles = len(out.ByProfile)
	out.ActiveNodes = len(out.ByNode)
	if len(out.ByNode) > 0 {
		out.TopNode = out.ByNode[0].NodeName
		out.TopNodeShare = out.ByNode[0].SharePct
	}

	for _, tp := range trendMap {
		out.Trend = append(out.Trend, *tp)
	}
	sort.Slice(out.Trend, func(i, j int) bool { return out.Trend[i].TS < out.Trend[j].TS })

	return out
}
