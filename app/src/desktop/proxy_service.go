//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"telegramarchivekit/internal/model"
	"telegramarchivekit/internal/platform"
)

const proxyUserAgent = "TelegramArchiveKit/" + model.Version

type ProxyProfile struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	URL              string                 `json:"url,omitempty"`
	Source           string                 `json:"source"` // subscription | file
	UpdatedAt        int64                  `json:"updatedAt"`
	Usage            ProxySubscriptionUsage `json:"usage"`
	NodeCount        int                    `json:"nodeCount"`
	SelectedGroup    string                 `json:"selectedGroup,omitempty"`
	SelectedNode     string                 `json:"selectedNode,omitempty"`
	StrategyMode     string                        `json:"strategyMode,omitempty"` // select | fallback | url-test | load-balance
	FailoverInterval int                           `json:"failoverInterval,omitempty"`
	CustomGroups     []ProxyCustomGroup            `json:"customGroups,omitempty"`
	GroupOverrides   map[string]ProxyGroupOverride `json:"groupOverrides,omitempty"`
	GroupOrder       []string                      `json:"groupOrder,omitempty"`
	LastError        string                        `json:"lastError,omitempty"`
}

type proxyDiskState struct {
	Version              int            `json:"version"`
	Enabled              bool           `json:"enabled"`
	InterfaceMode        string         `json:"interfaceMode"` // auto | manual | system
	InterfaceName        string         `json:"interfaceName,omitempty"`
	SubscriptionUseProxy bool           `json:"subscriptionUseProxy"`
	DelayTestURL         string         `json:"delayTestUrl,omitempty"`
	DelayAutoInterval    *int           `json:"delayAutoInterval,omitempty"` // nil=default 30s, 0=off, 10..300s
	ActiveProfileID      string         `json:"activeProfileId,omitempty"`
	Profiles             []ProxyProfile `json:"profiles"`
}

type ProxyNodeDTO struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Delay        int    `json:"delay"` // 0 = untested, -1 = timeout/failed, >0 = ms
	IsGroup      bool   `json:"isGroup,omitempty"`
	ResolvedNode string `json:"resolvedNode,omitempty"`
}

type ProxyGroupDTO struct {
	ID           string         `json:"id,omitempty"`
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	StrategyMode string         `json:"strategyMode"`
	Now          string         `json:"now"`
	Custom       bool           `json:"custom,omitempty"`
	Interval     int            `json:"interval,omitempty"`
	Icon         string         `json:"icon,omitempty"`
	Nodes        []ProxyNodeDTO `json:"nodes"`
}

type ProxySummaryDTO struct {
	Enabled         bool    `json:"enabled"`
	Running         bool    `json:"running"`
	ProfileName     string  `json:"profileName,omitempty"`
	NodeName        string  `json:"nodeName,omitempty"`
	EffectiveNode   string  `json:"effectiveNode,omitempty"`
	StrategyMode    string  `json:"strategyMode,omitempty"`
	Delay           int     `json:"delay,omitempty"`
	InterfaceName   string  `json:"interfaceName,omitempty"`
	MixedPort       int     `json:"mixedPort,omitempty"`
	CoreInstalled   bool    `json:"coreInstalled"`
	UpBps           float64 `json:"upBps,omitempty"`
	DownBps         float64 `json:"downBps,omitempty"`
	RealCountryCode string  `json:"realCountryCode,omitempty"`
	RealCountry     string  `json:"realCountry,omitempty"`
	RealCity        string  `json:"realCity,omitempty"`
}

type ProxyStatusDTO struct {
	CoreInstalled        bool                `json:"coreInstalled"`
	CorePath             string              `json:"corePath,omitempty"`
	CoreVersion          string              `json:"coreVersion,omitempty"`
	Enabled              bool                `json:"enabled"`
	Running              bool                `json:"running"`
	MixedPort            int                 `json:"mixedPort,omitempty"`
	InterfaceMode        string              `json:"interfaceMode"`
	InterfaceName        string              `json:"interfaceName,omitempty"`
	ResolvedInterface    string              `json:"resolvedInterface,omitempty"`
	Interfaces           []ProxyInterfaceDTO `json:"interfaces"`
	SubscriptionUseProxy bool                `json:"subscriptionUseProxy"`
	DelayTestURL         string              `json:"delayTestUrl"`
	DelayAutoInterval    int                 `json:"delayAutoInterval"`
	ActiveProfileID      string              `json:"activeProfileId,omitempty"`
	ActiveProfileName    string              `json:"activeProfileName,omitempty"`
	ActiveNode           string              `json:"activeNode,omitempty"`
	EffectiveNode        string              `json:"effectiveNode,omitempty"`
	ActiveGroup          string              `json:"activeGroup,omitempty"`
	StrategyMode         string              `json:"strategyMode"`
	FailoverInterval     int                 `json:"failoverInterval"`
	CustomGroups         []ProxyCustomGroup  `json:"customGroups"`
	GroupOrder           []string            `json:"groupOrder"`
	AllNodes             []ProxyNodeDTO      `json:"allNodes"`
	Profiles             []ProxyProfile      `json:"profiles"`
	Groups               []ProxyGroupDTO     `json:"groups"`
	ActiveEgress         *ProxyEgressDTO     `json:"activeEgress,omitempty"`
	LastError            string              `json:"lastError,omitempty"`
}

type ProxyEgressDTO struct {
	OK            bool   `json:"ok"`
	IP            string `json:"ip,omitempty"`
	Country       string `json:"country,omitempty"`
	CountryCode   string `json:"countryCode,omitempty"`
	Region        string `json:"region,omitempty"`
	City          string `json:"city,omitempty"`
	Org           string `json:"org,omitempty"`
	LatencyMs     int    `json:"latencyMs,omitempty"`
	TelegramMs    int    `json:"telegramMs,omitempty"`
	InterfaceName string `json:"interfaceName,omitempty"`
	NodeName      string `json:"nodeName,omitempty"`
	Error         string `json:"error,omitempty"`
}

type ProxyService struct {
	configDir   string
	statePath   string
	profilesDir string
	workDir     string
	fallbackURL func() string

	mu            sync.Mutex
	state         proxyDiskState
	runner        *mihomoRunner
	delays        map[string]int
	egressCache   map[string]ProxyEgressDTO
	lastError     string
	resolvedNIC   string
	effectiveNode string

	speedtest     *proxySpeedtestManager
	monitor       *proxyTrafficMonitor
	onRouteChange func()
	delayStopCh   chan struct{}
	delayWakeCh   chan struct{}
	delayStopOnce sync.Once
}

// SetOnRouteChange registers a callback invoked whenever the active proxy node,
// strategy or core process switches so active downloaders can immediately recycle
// stale TCP sockets onto the new route.
func (s *ProxyService) SetOnRouteChange(fn func()) {
	s.mu.Lock()
	s.onRouteChange = fn
	s.mu.Unlock()
}

func (s *ProxyService) notifyRouteChanged() {
	s.mu.Lock()
	fn := s.onRouteChange
	s.mu.Unlock()
	if fn != nil {
		go fn()
	}
}

func (s *ProxyService) closeActiveConnections(ctx context.Context) {
	if running, _ := s.runner.Running(); !running {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, _ = s.runner.apiRequest(cctx, http.MethodDelete, "/connections", nil)
}

const defaultDelayAutoInterval = 30

func normalizeDelayAutoInterval(v int) int {
	if v <= 0 {
		return 0
	}
	if v < 10 {
		return 10
	}
	if v > 300 {
		return 300
	}
	return v
}

func (s *ProxyService) delayTestURLLocked() string {
	return normalizeDelayTestURL(s.state.DelayTestURL)
}

func (s *ProxyService) delayAutoIntervalLocked() int {
	if s.state.DelayAutoInterval == nil {
		return defaultDelayAutoInterval
	}
	return normalizeDelayAutoInterval(*s.state.DelayAutoInterval)
}

func (s *ProxyService) wakeDelayPoller() {
	if s.delayWakeCh == nil {
		return
	}
	select {
	case s.delayWakeCh <- struct{}{}:
	default:
	}
}

func (s *ProxyService) runActiveDelayPoller() {
	var lastProbe time.Time
	var lastNode string
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()

	for {
		select {
		case <-s.delayStopCh:
			return
		case <-s.delayWakeCh:
			// Short debounce after node switch / core restart so Mihomo settles.
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(1200 * time.Millisecond)
		case <-timer.C:
			running, _ := s.runner.Running()
			s.mu.Lock()
			intervalSec := s.delayAutoIntervalLocked()
			node := s.effectiveNode
			if node == "" {
				if p := s.activeProfileLocked(); p != nil {
					node = p.SelectedNode
				}
			}
			s.mu.Unlock()

			if !running || intervalSec <= 0 || node == "" {
				timer.Reset(5 * time.Second)
				continue
			}

			interval := time.Duration(intervalSec) * time.Second
			if node == lastNode && !lastProbe.IsZero() && time.Since(lastProbe) < interval-500*time.Millisecond {
				timer.Reset(interval - time.Since(lastProbe))
				continue
			}

			pctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			_ = s.testSingleDelay(pctx, node)
			cancel()

			lastNode = node
			lastProbe = time.Now()
			timer.Reset(interval)
		}
	}
}

func NewProxyService(configDir string, fallbackProxy func() string) *ProxyService {
	s := &ProxyService{
		configDir:   configDir,
		statePath:   filepath.Join(configDir, "proxy-config.json"),
		profilesDir: filepath.Join(configDir, "proxy-profiles"),
		workDir:     filepath.Join(configDir, "proxy-runtime"),
		fallbackURL: fallbackProxy,
		runner:      &mihomoRunner{},
		delays:      make(map[string]int),
		egressCache: make(map[string]ProxyEgressDTO),
		speedtest:   newProxySpeedtestManager(),
		delayStopCh: make(chan struct{}),
		delayWakeCh: make(chan struct{}, 1),
		state: proxyDiskState{
			Version:       1,
			InterfaceMode: "auto",
			Profiles:      []ProxyProfile{},
		},
	}
	s.load()
	s.monitor = newProxyTrafficMonitor(configDir, s)
	go s.runActiveDelayPoller()
	return s
}

func (s *ProxyService) load() {
	raw, err := os.ReadFile(s.statePath)
	if err != nil {
		return
	}
	var disk proxyDiskState
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	if disk.InterfaceMode == "" {
		disk.InterfaceMode = "auto"
	}
	if disk.Profiles == nil {
		disk.Profiles = []ProxyProfile{}
	}
	s.state = disk
}

func (s *ProxyService) saveLocked() error {
	if err := os.MkdirAll(s.configDir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(s.statePath, data, 0600)
}

func (s *ProxyService) Start() {
	s.mu.Lock()
	shouldStart := s.state.Enabled && s.state.ActiveProfileID != ""
	s.mu.Unlock()
	if !shouldStart {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := s.restartCore(ctx); err != nil {
			s.mu.Lock()
			s.lastError = err.Error()
			s.mu.Unlock()
		}
	}()
}

func (s *ProxyService) Close() {
	s.delayStopOnce.Do(func() {
		if s.delayStopCh != nil {
			close(s.delayStopCh)
		}
	})
	if s.speedtest != nil {
		s.speedtest.Stop()
	}
	if s.monitor != nil {
		s.monitor.Close()
	}
	s.runner.Stop()
}

func (s *ProxyService) ActiveProxyURL() string {
	s.mu.Lock()
	enabled := s.state.Enabled
	s.mu.Unlock()
	if !enabled {
		return ""
	}
	if ok, port := s.runner.Running(); ok && port > 0 {
		return fmt.Sprintf("socks5://127.0.0.1:%d", port)
	}
	return ""
}

func (s *ProxyService) Summary() ProxySummaryDTO {
	corePath, _ := findMihomoCore()
	running, port := s.runner.Running()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := ProxySummaryDTO{
		Enabled:       s.state.Enabled,
		Running:       running,
		MixedPort:     port,
		InterfaceName: s.resolvedNIC,
		CoreInstalled: corePath != "",
	}
	if p := s.activeProfileLocked(); p != nil {
		out.ProfileName = p.Name
		out.NodeName = p.SelectedNode
		out.StrategyMode = normalizeProxyStrategy(p.StrategyMode)
		eff := s.effectiveNode
		if eff == "" {
			eff = p.SelectedNode
		}
		out.EffectiveNode = eff
		if d, ok := s.delays[eff]; ok && d != 0 {
			out.Delay = d
		} else if d, ok := s.delays[p.SelectedNode]; ok && d != 0 {
			out.Delay = d
		}
		if eg, ok := s.egressCache[p.ID+"|"+eff]; ok && eg.OK {
			out.RealCountryCode = eg.CountryCode
			out.RealCountry = eg.Country
			out.RealCity = eg.City
		}
	}
	if running && s.monitor != nil {
		out.UpBps, out.DownBps = s.monitor.LatestRates()
	}
	return out
}

func (s *ProxyService) activeProfileLocked() *ProxyProfile {
	for i := range s.state.Profiles {
		if s.state.Profiles[i].ID == s.state.ActiveProfileID {
			return &s.state.Profiles[i]
		}
	}
	return nil
}

func (s *ProxyService) profileFilePath(id string) string {
	return filepath.Join(s.profilesDir, id+".yaml")
}

func (s *ProxyService) resolveInterfaceLocked() ([]ProxyInterfaceDTO, string) {
	ifaces, autoNIC := listWindowsNetworkInterfaces()
	switch s.state.InterfaceMode {
	case "system":
		s.resolvedNIC = ""
	case "manual":
		s.resolvedNIC = strings.TrimSpace(s.state.InterfaceName)
	default:
		s.resolvedNIC = autoNIC
	}
	return ifaces, s.resolvedNIC
}

func (s *ProxyService) restartCore(ctx context.Context) error {
	corePath, _ := findMihomoCore()
	if corePath == "" {
		return errors.New("尚未安装 Mihomo 核心，请先点击「一键下载核心」或导入本地 mihomo.exe")
	}
	s.mu.Lock()
	profile := s.activeProfileLocked()
	if profile == nil {
		s.mu.Unlock()
		return errors.New("请先导入并选择一个代理配置")
	}
	profileID := profile.ID
	selectedGroup := profile.SelectedGroup
	selectedNode := profile.SelectedNode
	strategyMode := normalizeProxyStrategy(profile.StrategyMode)
	failoverInterval := normalizeFailoverInterval(profile.FailoverInterval, strategyMode)
	customGroups := slices.Clone(profile.CustomGroups)
	groupOverrides := maps.Clone(profile.GroupOverrides)
	delayURL := s.delayTestURLLocked()
	_, nic := s.resolveInterfaceLocked()
	s.mu.Unlock()

	rawYAML, err := os.ReadFile(s.profileFilePath(profileID))
	if err != nil {
		return fmt.Errorf("无法读取配置文件：%w", err)
	}
	opts := mihomoRuntimeOptions{
		InterfaceName:    nic,
		CustomGroups:     customGroups,
		GroupOverrides:   groupOverrides,
		StrategyMode:     strategyMode,
		StrategyGroup:    selectedGroup,
		PreferredNode:    selectedNode,
		FailoverInterval: failoverInterval,
		DelayTestURL:     delayURL,
	}
	if _, err := s.runner.Start(ctx, corePath, s.workDir, rawYAML, opts); err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.mu.Unlock()
		return err
	}

	s.mu.Lock()
	s.lastError = ""
	s.effectiveNode = ""
	s.mu.Unlock()
	if s.monitor != nil {
		s.monitor.ResetCounters()
	}

	// Restore remembered node or route GLOBAL through __TAK_STRATEGY__ for auto modes.
	groups, _, eff, err := s.fetchGroups(ctx)
	if err == nil && len(groups) > 0 {
		if strategyMode != "select" {
			payload, _ := json.Marshal(map[string]string{"name": takStrategyGroupName})
			if _, putErr := s.runner.apiRequest(ctx, http.MethodPut, "/proxies/GLOBAL", payload); putErr == nil {
				_, _, eff, _ = s.fetchGroups(ctx)
				if eff != "" {
					s.mu.Lock()
					s.effectiveNode = eff
					s.mu.Unlock()
				}
				s.wakeDelayPoller()
				s.notifyRouteChanged()
				return nil
			}
		}
		targetGroup := selectedGroup
		targetNode := selectedNode
		if !s.nodeExistsInGroups(groups, targetNode) {
			targetGroup, targetNode = pickInitialGroupAndNode(groups, targetGroup)
		}
		if targetNode != "" {
			_ = s.applySelection(ctx, targetGroup, targetNode)
		}
	}
	s.wakeDelayPoller()
	s.notifyRouteChanged()
	return nil
}

func (s *ProxyService) nodeExistsInGroups(groups []ProxyGroupDTO, node string) bool {
	if node == "" {
		return false
	}
	for _, g := range groups {
		for _, n := range g.Nodes {
			if n.Name == node {
				return true
			}
		}
	}
	return false
}

func pickInitialGroupAndNode(groups []ProxyGroupDTO, preferredGroup string) (string, string) {
	skip := func(name string) bool {
		upper := strings.ToUpper(strings.TrimSpace(name))
		return upper == "DIRECT" || upper == "REJECT" || upper == "REJECT-DROP" || upper == "PASS"
	}
	for _, g := range groups {
		if preferredGroup != "" && g.Name == preferredGroup {
			for _, n := range g.Nodes {
				if !skip(n.Name) {
					return g.Name, n.Name
				}
			}
		}
	}
	for _, g := range groups {
		for _, n := range g.Nodes {
			if !skip(n.Name) {
				return g.Name, n.Name
			}
		}
	}
	if len(groups) > 0 && len(groups[0].Nodes) > 0 {
		return groups[0].Name, groups[0].Nodes[0].Name
	}
	return "", ""
}

func (s *ProxyService) applySelection(ctx context.Context, groupName, nodeName string) error {
	payload, _ := json.Marshal(map[string]string{"name": nodeName})
	if _, err := s.runner.apiRequest(ctx, http.MethodPut, "/proxies/GLOBAL", payload); err != nil {
		return err
	}
	if groupName != "" && !strings.EqualFold(groupName, "GLOBAL") {
		_, _ = s.runner.apiRequest(ctx, http.MethodPut, "/proxies/"+url.PathEscape(groupName), payload)
	}
	s.mu.Lock()
	if p := s.activeProfileLocked(); p != nil {
		if groupName != "" {
			p.SelectedGroup = groupName
		}
		p.SelectedNode = nodeName
		_ = s.saveLocked()
	}
	s.effectiveNode = nodeName
	s.mu.Unlock()
	s.closeActiveConnections(ctx)
	s.wakeDelayPoller()
	s.notifyRouteChanged()
	return nil
}

type mihomoProxiesResp struct {
	Proxies map[string]struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Now     string   `json:"now"`
		All     []string `json:"all"`
		History []struct {
			Delay int `json:"delay"`
		} `json:"history"`
	} `json:"proxies"`
}

func resolveLeafNow(parsed *mihomoProxiesResp, start string) string {
	cur := strings.TrimSpace(start)
	visited := map[string]bool{}
	for cur != "" && !visited[cur] {
		visited[cur] = true
		p, ok := parsed.Proxies[cur]
		if !ok || len(p.All) == 0 || strings.TrimSpace(p.Now) == "" {
			return cur
		}
		cur = strings.TrimSpace(p.Now)
	}
	return cur
}

func (s *ProxyService) fetchGroups(ctx context.Context) ([]ProxyGroupDTO, []ProxyNodeDTO, string, error) {
	if running, _ := s.runner.Running(); !running {
		return []ProxyGroupDTO{}, []ProxyNodeDTO{}, "", nil
	}
	data, err := s.runner.apiRequest(ctx, http.MethodGet, "/proxies", nil)
	if err != nil {
		return nil, nil, "", err
	}
	var parsed mihomoProxiesResp
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, nil, "", err
	}
	s.mu.Lock()
	delayMap := make(map[string]int, len(s.delays))
	for k, v := range s.delays {
		delayMap[k] = v
	}
	activeNode := ""
	var customGroups []ProxyCustomGroup
	var groupOverrides map[string]ProxyGroupOverride
	var savedOrder []string
	if p := s.activeProfileLocked(); p != nil {
		activeNode = p.SelectedNode
		customGroups = slices.Clone(p.CustomGroups)
		groupOverrides = maps.Clone(p.GroupOverrides)
		savedOrder = slices.Clone(p.GroupOrder)
	}
	s.mu.Unlock()

	customByName := make(map[string]ProxyCustomGroup, len(customGroups))
	for _, cg := range customGroups {
		customByName[strings.TrimSpace(cg.Name)] = cg
	}

	effectiveNode := ""
	if g, ok := parsed.Proxies["GLOBAL"]; ok && g.Now != "" {
		effectiveNode = resolveLeafNow(&parsed, g.Now)
		if effectiveNode != "" && !isBuiltInPseudoNode(effectiveNode) {
			activeNode = effectiveNode
		}
	}
	if effectiveNode != "" {
		s.mu.Lock()
		s.effectiveNode = effectiveNode
		s.mu.Unlock()
	}

	// Collect all leaf proxy nodes (excluding groups and built-in pseudo-nodes)
	// in subscription order via GLOBAL.All.
	var allNodes []ProxyNodeDTO
	seenLeaf := map[string]bool{}
	addLeaf := func(nodeName string) {
		if seenLeaf[nodeName] || isBuiltInPseudoNode(nodeName) || nodeName == "GLOBAL" || nodeName == takStrategyGroupName {
			return
		}
		np, ok := parsed.Proxies[nodeName]
		if !ok || len(np.All) > 0 {
			return
		}
		seenLeaf[nodeName] = true
		d := delayMap[nodeName]
		if d == 0 && len(np.History) > 0 {
			d = np.History[len(np.History)-1].Delay
		}
		allNodes = append(allNodes, ProxyNodeDTO{
			Name:  nodeName,
			Type:  np.Type,
			Delay: d,
		})
	}
	if global, ok := parsed.Proxies["GLOBAL"]; ok {
		for _, name := range global.All {
			addLeaf(name)
		}
	}
	for name := range parsed.Proxies {
		addLeaf(name)
	}

	// Preserve group order: savedOrder first, then custom groups, then GLOBAL.All order.
	var groupOrder []string
	seen := map[string]bool{}
	addGroup := func(name string) {
		if name == "" || name == "GLOBAL" || name == takStrategyGroupName || seen[name] {
			return
		}
		if p, exists := parsed.Proxies[name]; exists && len(p.All) > 0 {
			seen[name] = true
			groupOrder = append(groupOrder, name)
		}
	}
	for _, name := range savedOrder {
		addGroup(name)
	}
	for _, cg := range customGroups {
		addGroup(strings.TrimSpace(cg.Name))
	}
	if global, ok := parsed.Proxies["GLOBAL"]; ok {
		for _, name := range global.All {
			addGroup(name)
		}
	}
	for name := range parsed.Proxies {
		addGroup(name)
	}

	out := make([]ProxyGroupDTO, 0, len(groupOrder))
	for _, gName := range groupOrder {
		gp := parsed.Proxies[gName]
		nodes := make([]ProxyNodeDTO, 0, len(gp.All))
		for _, nodeName := range gp.All {
			if nodeName == takStrategyGroupName || isBuiltInPseudoNode(nodeName) {
				continue
			}
			np, ok := parsed.Proxies[nodeName]
			if !ok {
				continue
			}
			d := delayMap[nodeName]
			if d == 0 && len(np.History) > 0 {
				d = np.History[len(np.History)-1].Delay
			}
			isGrp := len(np.All) > 0
			resolved := ""
			if isGrp {
				resolved = resolveLeafNow(&parsed, nodeName)
				if resolved == nodeName {
					resolved = ""
				}
			}
			nodes = append(nodes, ProxyNodeDTO{
				Name:         nodeName,
				Type:         np.Type,
				Delay:        d,
				IsGroup:      isGrp,
				ResolvedNode: resolved,
			})
		}
		if len(nodes) == 0 {
			continue
		}
		nowVal := gp.Now
		if effectiveNode != "" && slices.ContainsFunc(nodes, func(n ProxyNodeDTO) bool { return n.Name == effectiveNode }) {
			nowVal = effectiveNode
		} else if activeNode != "" && slices.ContainsFunc(nodes, func(n ProxyNodeDTO) bool { return n.Name == activeNode }) {
			nowVal = activeNode
		}
		defaultMode := mihomoTypeToStrategy(gp.Type)
		dto := ProxyGroupDTO{
			Name:         gName,
			Type:         gp.Type,
			StrategyMode: defaultMode,
			Now:          nowVal,
			Interval:     normalizeFailoverInterval(0, defaultMode),
			Nodes:        nodes,
		}
		if cg, isCustom := customByName[gName]; isCustom {
			dto.Custom = true
			dto.ID = cg.ID
			dto.StrategyMode = normalizeProxyStrategy(cg.Type)
			dto.Interval = normalizeFailoverInterval(cg.Interval, dto.StrategyMode)
			dto.Icon = strings.TrimSpace(cg.Icon)
		} else if ov, hasOv := groupOverrides[gName]; hasOv {
			if strings.TrimSpace(ov.Type) != "" {
				dto.StrategyMode = normalizeProxyStrategy(ov.Type)
			}
			if ov.Interval > 0 {
				dto.Interval = normalizeFailoverInterval(ov.Interval, dto.StrategyMode)
			} else {
				dto.Interval = normalizeFailoverInterval(0, dto.StrategyMode)
			}
			dto.Icon = strings.TrimSpace(ov.Icon)
		}
		out = append(out, dto)
	}

	// Fallback: if subscription had only raw nodes and no groups, expose allNodes.
	if len(out) == 0 && len(allNodes) > 0 {
		out = append(out, ProxyGroupDTO{
			Name:  "全部节点",
			Type:  "Selector",
			Now:   effectiveNode,
			Nodes: allNodes,
		})
	}
	return out, allNodes, effectiveNode, nil
}

func (s *ProxyService) Status(ctx context.Context) ProxyStatusDTO {
	corePath, coreVer := findMihomoCore()
	running, port := s.runner.Running()
	groups, allNodes, effectiveNode, _ := s.fetchGroups(ctx)

	s.mu.Lock()
	ifaces, resolvedNIC := s.resolveInterfaceLocked()
	profiles := slices.Clone(s.state.Profiles)
	activeID := s.state.ActiveProfileID
	activeName, activeNode, activeGroup := "", "", ""
	strategyMode := "select"
	failoverInterval := 60
	var customGroups []ProxyCustomGroup
	var groupOrder []string
	if p := s.activeProfileLocked(); p != nil {
		activeName = p.Name
		activeNode = p.SelectedNode
		activeGroup = p.SelectedGroup
		strategyMode = normalizeProxyStrategy(p.StrategyMode)
		failoverInterval = normalizeFailoverInterval(p.FailoverInterval, strategyMode)
		customGroups = slices.Clone(p.CustomGroups)
		groupOrder = slices.Clone(p.GroupOrder)
	}
	if effectiveNode == "" {
		effectiveNode = activeNode
	}
	var cachedEgress *ProxyEgressDTO
	if activeID != "" && effectiveNode != "" {
		if eg, ok := s.egressCache[activeID+"|"+effectiveNode]; ok && eg.OK {
			cp := eg
			cachedEgress = &cp
		}
	}
	out := ProxyStatusDTO{
		CoreInstalled:        corePath != "",
		CorePath:             corePath,
		CoreVersion:          coreVer,
		Enabled:              s.state.Enabled,
		Running:              running,
		MixedPort:            port,
		InterfaceMode:        s.state.InterfaceMode,
		InterfaceName:        s.state.InterfaceName,
		ResolvedInterface:    resolvedNIC,
		Interfaces:           ifaces,
		SubscriptionUseProxy: s.state.SubscriptionUseProxy,
		DelayTestURL:         s.delayTestURLLocked(),
		DelayAutoInterval:    s.delayAutoIntervalLocked(),
		ActiveProfileID:      activeID,
		ActiveProfileName:    activeName,
		ActiveNode:           activeNode,
		EffectiveNode:        effectiveNode,
		ActiveGroup:          activeGroup,
		StrategyMode:         strategyMode,
		FailoverInterval:     failoverInterval,
		CustomGroups:         customGroups,
		GroupOrder:           groupOrder,
		AllNodes:             allNodes,
		Profiles:             profiles,
		Groups:               groups,
		ActiveEgress:         cachedEgress,
		LastError:            s.lastError,
	}
	s.mu.Unlock()
	if out.Interfaces == nil {
		out.Interfaces = []ProxyInterfaceDTO{}
	}
	if out.Groups == nil {
		out.Groups = []ProxyGroupDTO{}
	}
	if out.CustomGroups == nil {
		out.CustomGroups = []ProxyCustomGroup{}
	}
	if out.GroupOrder == nil {
		out.GroupOrder = []string{}
	}
	if out.AllNodes == nil {
		out.AllNodes = []ProxyNodeDTO{}
	}
	return out
}

func (s *ProxyService) downloadSubscription(ctx context.Context, subURL string, useProxy bool) ([]byte, ProxySubscriptionUsage, error) {
	subURL = strings.TrimSpace(subURL)
	parsed, err := url.Parse(subURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, ProxySubscriptionUsage{}, errors.New("请输入有效的 http:// 或 https:// 订阅链接")
	}
	rawProxy := ""
	if useProxy {
		rawProxy = s.ActiveProxyURL()
		if rawProxy == "" && s.fallbackURL != nil {
			rawProxy = s.fallbackURL()
		}
	}
	var client *http.Client
	if useProxy {
		client = proxyAwareHTTPClient(rawProxy, 25*time.Second)
	} else {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		tr.DisableKeepAlives = true
		tr.IdleConnTimeout = 15 * time.Second
		client = &http.Client{Timeout: 25 * time.Second, Transport: tr}
	}
	defer closeHTTPClient(client)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subURL, nil)
	if err != nil {
		return nil, ProxySubscriptionUsage{}, err
	}
	// Use standard Clash Meta / FlClash UA so providers return Clash YAML format.
	req.Header.Set("User-Agent", "clash.meta/1.19.0 FlClash")
	resp, err := client.Do(req)
	if err != nil {
		return nil, ProxySubscriptionUsage{}, fmt.Errorf("拉取订阅失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, ProxySubscriptionUsage{}, fmt.Errorf("订阅服务器返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, ProxySubscriptionUsage{}, err
	}
	cleanYAML, err := normalizeClashYAML(body)
	if err != nil {
		return nil, ProxySubscriptionUsage{}, err
	}
	usage := parseSubscriptionUserInfo(resp.Header.Get("subscription-userinfo"))
	return cleanYAML, usage, nil
}

func (s *ProxyService) testSingleDelay(ctx context.Context, nodeName string) int {
	s.mu.Lock()
	testURL := s.delayTestURLLocked()
	s.mu.Unlock()
	path := fmt.Sprintf("/proxies/%s/delay?timeout=5000&url=%s", url.PathEscape(nodeName), url.QueryEscape(testURL))
	data, err := s.runner.apiRequest(ctx, http.MethodGet, path, nil)
	delay := -1
	if err == nil {
		var resp struct {
			Delay int `json:"delay"`
		}
		if json.Unmarshal(data, &resp) == nil && resp.Delay > 0 {
			delay = resp.Delay
		}
	}
	s.mu.Lock()
	s.delays[nodeName] = delay
	s.mu.Unlock()
	return delay
}

func (s *ProxyService) CheckEgress(ctx context.Context) ProxyEgressDTO {
	running, port := s.runner.Running()
	s.mu.Lock()
	nic := s.resolvedNIC
	nodeName := ""
	if p := s.activeProfileLocked(); p != nil {
		nodeName = p.SelectedNode
	}
	s.mu.Unlock()
	if !running || port <= 0 {
		return ProxyEgressDTO{OK: false, Error: "内置代理当前未运行，请先开启代理并选择配置"}
	}
	proxyURL := fmt.Sprintf("socks5://127.0.0.1:%d", port)
	client := proxyAwareHTTPClient(proxyURL, 10*time.Second)
	defer closeHTTPClient(client)

	// Probe Telegram DC2 reachability through the active SOCKS5 proxy.
	tgMs := 0
	{
		start := time.Now()
		d := proxyDialer(proxyURL)
		tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, err := d(tctx, "tcp", "149.154.167.50:443")
		cancel()
		if err == nil {
			_ = conn.Close()
			tgMs = int(time.Since(start).Milliseconds())
			if tgMs <= 0 {
				tgMs = 1
			}
		}
	}

	// Prefer IPv4-only geoip first so dual-stack nodes report clean IPv4
	// addresses rather than long IPv6 strings.
	endpoints := []string{
		"https://api-ipv4.ip.sb/geoip",
		"https://ipwho.is/",
		"https://ipinfo.io/json",
		"https://api.ip.sb/geoip",
	}
	var lastErr error
	for _, ep := range endpoints {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", proxyUserAgent)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		var m map[string]any
		if json.Unmarshal(body, &m) != nil {
			continue
		}
		ip, _ := m["ip"].(string)
		ip = strings.TrimSpace(ip)
		if ip == "" {
			continue
		}
		// If a fallback geoip endpoint returned IPv6, try quick IPv4-only
		// endpoints over the same proxy so the UI shows IPv4 whenever available.
		if strings.Contains(ip, ":") {
			if v4 := resolveProxyIPv4(ctx, proxyURL); v4 != "" {
				ip = v4
			}
		}
		country, _ := m["country"].(string)
		countryCode, _ := m["country_code"].(string)
		if countryCode == "" && len(country) == 2 {
			countryCode = strings.ToUpper(country)
		}
		if country == "" {
			country = countryCode
		}
		countryCode = strings.ToUpper(strings.TrimSpace(countryCode))
		region, _ := m["region"].(string)
		city, _ := m["city"].(string)
		org, _ := m["organization"].(string)
		if org == "" {
			org, _ = m["org"].(string)
		}
		if org == "" {
			if connMap, ok := m["connection"].(map[string]any); ok {
				org, _ = connMap["org"].(string)
			}
		}
		result := ProxyEgressDTO{
			OK:            true,
			IP:            ip,
			Country:       country,
			CountryCode:   countryCode,
			Region:        region,
			City:          city,
			Org:           org,
			LatencyMs:     int(time.Since(start).Milliseconds()),
			TelegramMs:    tgMs,
			InterfaceName: nic,
			NodeName:      nodeName,
		}
		s.mu.Lock()
		profID := s.state.ActiveProfileID
		eff := s.effectiveNode
		if eff == "" {
			eff = nodeName
		}
		if profID != "" && eff != "" {
			if s.egressCache == nil {
				s.egressCache = make(map[string]ProxyEgressDTO)
			}
			s.egressCache[profID+"|"+eff] = result
		}
		s.mu.Unlock()
		return result
	}
	errMsg := "无法通过内置代理获取出口 IP，请检查所选节点是否可用"
	if lastErr != nil {
		errMsg = fmt.Sprintf("出口探测失败：%v", lastErr)
	}
	return ProxyEgressDTO{
		OK:            false,
		TelegramMs:    tgMs,
		InterfaceName: nic,
		NodeName:      nodeName,
		Error:         errMsg,
	}
}

func resolveProxyIPv4(ctx context.Context, proxyURL string) string {
	client := proxyAwareHTTPClient(proxyURL, 4*time.Second)
	defer closeHTTPClient(client)
	eps := []string{
		"https://api4.ipify.org",
		"https://api-ipv4.ip.sb/ip",
		"https://ipv4.icanhazip.com",
	}
	for _, ep := range eps {
		tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		req, err := http.NewRequestWithContext(tctx, http.MethodGet, ep, nil)
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("User-Agent", proxyUserAgent)
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		candidate := strings.TrimSpace(string(body))
		if parsed := net.ParseIP(candidate); parsed != nil && parsed.To4() != nil {
			return parsed.To4().String()
		}
	}
	return ""
}

func (s *ProxyService) RPC(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var p struct {
		ID                   string   `json:"id"`
		Name                 string   `json:"name"`
		URL                  string   `json:"url"`
		Path                 string   `json:"path"`
		Enabled              *bool    `json:"enabled"`
		InterfaceMode        string   `json:"interfaceMode"`
		InterfaceName        string   `json:"interfaceName"`
		SubscriptionUseProxy *bool    `json:"subscriptionUseProxy"`
		UseProxy             *bool    `json:"useProxy"`
		DelayTestURL         *string  `json:"delayTestUrl"`
		DelayAutoInterval    *int     `json:"delayAutoInterval"`
		Group                string   `json:"group"`
		Node                 string   `json:"node"`
		StrategyMode         string   `json:"strategyMode"`
		FailoverInterval     int      `json:"failoverInterval"`
		Type                 string   `json:"type"`
		Interval             int      `json:"interval"`
		Icon                 *string  `json:"icon"`
		Nodes                []string `json:"nodes"`
		Order                []string `json:"order"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &p)
	}

	switch method {
	case "proxyStatus":
		return s.Status(ctx), nil

	case "proxyInstallCore":
		fallback := ""
		if s.fallbackURL != nil {
			fallback = s.fallbackURL()
		}
		if _, _, err := installLatestMihomoCore(ctx, fallback); err != nil {
			return nil, err
		}
		return s.Status(ctx), nil

	case "proxyImportCore":
		s.runner.Stop()
		if _, _, err := importLocalMihomoCore(p.Path); err != nil {
			return nil, err
		}
		s.mu.Lock()
		shouldRestart := s.state.Enabled && s.state.ActiveProfileID != ""
		s.mu.Unlock()
		if shouldRestart {
			_ = s.restartCore(ctx)
		}
		return s.Status(ctx), nil

	case "proxyImportSubscription":
		name := strings.TrimSpace(p.Name)
		if name == "" {
			if u, err := url.Parse(strings.TrimSpace(p.URL)); err == nil && u.Host != "" {
				name = u.Host
			} else {
				name = "未命名订阅"
			}
		}
		useProxy := s.state.SubscriptionUseProxy
		if p.UseProxy != nil {
			useProxy = *p.UseProxy
		}
		cleanYAML, usage, err := s.downloadSubscription(ctx, p.URL, useProxy)
		if err != nil {
			return nil, err
		}
		summary, err := inspectClashYAML(cleanYAML)
		if err != nil {
			return nil, err
		}
		id := "prof-" + randomHexToken(6)
		if err := os.MkdirAll(s.profilesDir, 0700); err != nil {
			return nil, err
		}
		if err := platform.AtomicWriteFile(s.profileFilePath(id), cleanYAML, 0600); err != nil {
			return nil, err
		}
		prof := ProxyProfile{
			ID:            id,
			Name:          name,
			URL:           strings.TrimSpace(p.URL),
			Source:        "subscription",
			UpdatedAt:     time.Now().UnixMilli(),
			Usage:         usage,
			NodeCount:     summary.NodeCount,
			SelectedGroup: summary.DefaultGroup,
			SelectedNode:  summary.FirstNode,
		}
		s.mu.Lock()
		s.state.Profiles = append(s.state.Profiles, prof)
		if s.state.ActiveProfileID == "" {
			s.state.ActiveProfileID = id
		}
		saveErr := s.saveLocked()
		shouldRestart := s.state.Enabled && s.state.ActiveProfileID == id
		s.mu.Unlock()
		if saveErr != nil {
			return nil, saveErr
		}
		if shouldRestart {
			_ = s.restartCore(ctx)
		}
		return s.Status(ctx), nil

	case "proxyImportFile":
		filePath := strings.TrimSpace(p.Path)
		if filePath == "" {
			return nil, errors.New("未选择配置文件")
		}
		rawBytes, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("读取配置文件失败：%w", err)
		}
		cleanYAML, err := normalizeClashYAML(rawBytes)
		if err != nil {
			return nil, err
		}
		summary, err := inspectClashYAML(cleanYAML)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
		}
		id := "prof-" + randomHexToken(6)
		if err := os.MkdirAll(s.profilesDir, 0700); err != nil {
			return nil, err
		}
		if err := platform.AtomicWriteFile(s.profileFilePath(id), cleanYAML, 0600); err != nil {
			return nil, err
		}
		prof := ProxyProfile{
			ID:            id,
			Name:          name,
			Source:        "file",
			UpdatedAt:     time.Now().UnixMilli(),
			NodeCount:     summary.NodeCount,
			SelectedGroup: summary.DefaultGroup,
			SelectedNode:  summary.FirstNode,
		}
		s.mu.Lock()
		s.state.Profiles = append(s.state.Profiles, prof)
		if s.state.ActiveProfileID == "" {
			s.state.ActiveProfileID = id
		}
		saveErr := s.saveLocked()
		shouldRestart := s.state.Enabled && s.state.ActiveProfileID == id
		s.mu.Unlock()
		if saveErr != nil {
			return nil, saveErr
		}
		if shouldRestart {
			_ = s.restartCore(ctx)
		}
		return s.Status(ctx), nil

	case "proxyUpdateProfile":
		s.mu.Lock()
		idx := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID })
		if idx < 0 {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		subURL := s.state.Profiles[idx].URL
		useProxy := s.state.SubscriptionUseProxy
		s.mu.Unlock()
		if p.UseProxy != nil {
			useProxy = *p.UseProxy
		}
		if subURL == "" {
			return nil, errors.New("本地导入的配置没有订阅链接，无法在线更新")
		}
		cleanYAML, usage, err := s.downloadSubscription(ctx, subURL, useProxy)
		if err != nil {
			s.mu.Lock()
			if i := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID }); i >= 0 {
				s.state.Profiles[i].LastError = err.Error()
				_ = s.saveLocked()
			}
			s.mu.Unlock()
			return nil, err
		}
		summary, err := inspectClashYAML(cleanYAML)
		if err != nil {
			return nil, err
		}
		if err := platform.AtomicWriteFile(s.profileFilePath(p.ID), cleanYAML, 0600); err != nil {
			return nil, err
		}
		s.mu.Lock()
		shouldRestart := false
		if i := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID }); i >= 0 {
			s.state.Profiles[i].UpdatedAt = time.Now().UnixMilli()
			s.state.Profiles[i].Usage = usage
			s.state.Profiles[i].NodeCount = summary.NodeCount
			s.state.Profiles[i].LastError = ""
			if s.state.Profiles[i].SelectedGroup == "" {
				s.state.Profiles[i].SelectedGroup = summary.DefaultGroup
			}
			shouldRestart = s.state.Enabled && s.state.ActiveProfileID == p.ID
			_ = s.saveLocked()
		}
		s.mu.Unlock()
		if shouldRestart {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxyRenameProfile":
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, errors.New("配置名称不能为空")
		}
		s.mu.Lock()
		idx := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID })
		if idx < 0 {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		s.state.Profiles[idx].Name = name
		if strings.TrimSpace(p.URL) != "" {
			s.state.Profiles[idx].URL = strings.TrimSpace(p.URL)
			s.state.Profiles[idx].Source = "subscription"
		}
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return s.Status(ctx), nil

	case "proxyDeleteProfile":
		s.mu.Lock()
		idx := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID })
		if idx < 0 {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		wasActive := s.state.ActiveProfileID == p.ID
		s.state.Profiles = slices.Delete(s.state.Profiles, idx, idx+1)
		if wasActive {
			if len(s.state.Profiles) > 0 {
				s.state.ActiveProfileID = s.state.Profiles[0].ID
			} else {
				s.state.ActiveProfileID = ""
				s.state.Enabled = false
			}
		}
		err := s.saveLocked()
		enabled := s.state.Enabled
		hasActive := s.state.ActiveProfileID != ""
		s.mu.Unlock()
		_ = os.Remove(s.profileFilePath(p.ID))
		if err != nil {
			return nil, err
		}
		if wasActive {
			if enabled && hasActive {
				_ = s.restartCore(ctx)
			} else {
				s.runner.Stop()
			}
		}
		return s.Status(ctx), nil

	case "proxySelectProfile":
		s.mu.Lock()
		idx := slices.IndexFunc(s.state.Profiles, func(item ProxyProfile) bool { return item.ID == p.ID })
		if idx < 0 {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		s.state.ActiveProfileID = p.ID
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxySetDelayConfig":
		urlChanged := false
		s.mu.Lock()
		if p.DelayTestURL != nil {
			rawURL := strings.TrimSpace(*p.DelayTestURL)
			if rawURL != "" {
				parsed, perr := url.Parse(rawURL)
				if perr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
					s.mu.Unlock()
					return nil, errors.New("请输入有效的 http:// 或 https:// 延迟测试地址")
				}
			}
			nextURL := normalizeDelayTestURL(rawURL)
			if s.delayTestURLLocked() != nextURL {
				urlChanged = true
			}
			s.state.DelayTestURL = nextURL
		}
		if p.DelayAutoInterval != nil {
			v := normalizeDelayAutoInterval(*p.DelayAutoInterval)
			s.state.DelayAutoInterval = &v
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled && urlChanged {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		} else if enabled {
			s.wakeDelayPoller()
		}
		return s.Status(ctx), nil

	case "proxySetEnabled":
		if p.Enabled == nil {
			return nil, errors.New("缺少代理开关状态")
		}
		enable := *p.Enabled
		if enable {
			s.mu.Lock()
			if s.state.ActiveProfileID == "" && len(s.state.Profiles) > 0 {
				s.state.ActiveProfileID = s.state.Profiles[0].ID
			}
			s.state.Enabled = true
			_ = s.saveLocked()
			s.mu.Unlock()
			if err := s.restartCore(ctx); err != nil {
				s.mu.Lock()
				s.state.Enabled = false
				_ = s.saveLocked()
				s.mu.Unlock()
				return nil, err
			}
		} else {
			s.mu.Lock()
			s.state.Enabled = false
			s.lastError = ""
			_ = s.saveLocked()
			s.mu.Unlock()
			s.runner.Stop()
			s.notifyRouteChanged()
		}
		return s.Status(ctx), nil

	case "proxySetInterface":
		mode := strings.TrimSpace(p.InterfaceMode)
		if mode != "auto" && mode != "manual" && mode != "system" {
			mode = "auto"
		}
		s.mu.Lock()
		s.state.InterfaceMode = mode
		if mode == "manual" {
			s.state.InterfaceName = strings.TrimSpace(p.InterfaceName)
		}
		if p.SubscriptionUseProxy != nil {
			s.state.SubscriptionUseProxy = *p.SubscriptionUseProxy
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxySelectNode":
		nodeName := strings.TrimSpace(p.Node)
		groupName := strings.TrimSpace(p.Group)
		if nodeName == "" {
			return nil, errors.New("请选择有效的节点")
		}
		if running, _ := s.runner.Running(); !running {
			return nil, errors.New("内置代理未运行，请先开启代理开关")
		}
		groupsBefore, _, _, _ := s.fetchGroups(ctx)
		targetGroupMode := "select"
		targetGroupInterval := 60
		for _, g := range groupsBefore {
			if g.Name == groupName {
				targetGroupMode = normalizeProxyStrategy(g.StrategyMode)
				targetGroupInterval = normalizeFailoverInterval(g.Interval, targetGroupMode)
				break
			}
		}
		s.mu.Lock()
		prevStrategy := "select"
		curStrategy := "select"
		if prof := s.activeProfileLocked(); prof != nil {
			prevStrategy = normalizeProxyStrategy(prof.StrategyMode)
			if groupName != "" {
				curStrategy = targetGroupMode
				prof.SelectedGroup = groupName
			} else {
				curStrategy = prevStrategy
			}
			if curStrategy == "fallback" {
				prof.StrategyMode = "fallback"
				prof.FailoverInterval = targetGroupInterval
				prof.SelectedNode = nodeName
				_ = s.saveLocked()
			} else {
				curStrategy = "select"
				prof.StrategyMode = "select"
				if groupName != "" {
					s.setGroupStrategyLocked(prof, groupName, "select", 0, nil)
				}
				prof.SelectedNode = nodeName
				_ = s.saveLocked()
			}
		}
		s.mu.Unlock()
		if curStrategy == "fallback" || prevStrategy != "select" {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
			return s.Status(ctx), nil
		}
		if err := s.applySelection(ctx, groupName, nodeName); err != nil {
			return nil, err
		}
		return s.Status(ctx), nil

	case "proxySetStrategy":
		mode := normalizeProxyStrategy(p.StrategyMode)
		groupName := strings.TrimSpace(p.Group)
		nodeName := strings.TrimSpace(p.Node)
		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("请先导入并选择一个代理配置")
		}
		prof.StrategyMode = mode
		if p.FailoverInterval > 0 {
			prof.FailoverInterval = normalizeFailoverInterval(p.FailoverInterval, mode)
		} else if prof.FailoverInterval <= 0 {
			prof.FailoverInterval = normalizeFailoverInterval(0, mode)
		}
		if groupName != "" {
			prof.SelectedGroup = groupName
		}
		if prof.SelectedGroup != "" {
			s.setGroupStrategyLocked(prof, prof.SelectedGroup, mode, prof.FailoverInterval, p.Icon)
		}
		if nodeName != "" {
			prof.SelectedNode = nodeName
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxySetGroupStrategy":
		groupName := strings.TrimSpace(p.Group)
		if groupName == "" {
			return nil, errors.New("缺少分组名称")
		}
		modeProvided := strings.TrimSpace(p.StrategyMode) != ""
		intervalProvided := p.FailoverInterval > 0 || p.Interval > 0
		reqInterval := p.FailoverInterval
		if reqInterval <= 0 {
			reqInterval = p.Interval
		}
		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("请先导入并选择一个代理配置")
		}
		var newMode string
		if modeProvided {
			newMode = normalizeProxyStrategy(p.StrategyMode)
		}
		effMode, effInterval := s.setGroupStrategyLocked(prof, groupName, newMode, reqInterval, p.Icon)
		// If this group is currently the active routing group, keep active routing strategy synced.
		if prof.SelectedGroup == groupName && (modeProvided || intervalProvided) {
			prof.StrategyMode = effMode
			prof.FailoverInterval = effInterval
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled && (modeProvided || intervalProvided) {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxyUseGroup":
		groupName := strings.TrimSpace(p.Group)
		if groupName == "" {
			return nil, errors.New("缺少分组名称")
		}
		groupsNow, _, _, _ := s.fetchGroups(ctx)
		var matchedGroup *ProxyGroupDTO
		for i := range groupsNow {
			if groupsNow[i].Name == groupName {
				matchedGroup = &groupsNow[i]
				break
			}
		}
		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("请先导入并选择一个代理配置")
		}
		prevStrategy := normalizeProxyStrategy(prof.StrategyMode)
		targetMode := "select"
		targetInterval := 60
		if matchedGroup != nil {
			targetMode = normalizeProxyStrategy(matchedGroup.StrategyMode)
			targetInterval = normalizeFailoverInterval(matchedGroup.Interval, targetMode)
		} else {
			targetMode, targetInterval = s.resolveGroupStrategyLocked(prof, groupName)
		}
		if strings.TrimSpace(p.StrategyMode) != "" {
			targetMode = normalizeProxyStrategy(p.StrategyMode)
			reqInt := p.FailoverInterval
			if reqInt <= 0 {
				reqInt = p.Interval
			}
			targetMode, targetInterval = s.setGroupStrategyLocked(prof, groupName, targetMode, reqInt, nil)
		}
		prof.SelectedGroup = groupName
		prof.StrategyMode = targetMode
		prof.FailoverInterval = targetInterval
		targetNode := ""
		if matchedGroup != nil {
			hasCurrent := false
			for _, n := range matchedGroup.Nodes {
				if n.Name == prof.SelectedNode {
					hasCurrent = true
					targetNode = n.Name
					break
				}
			}
			if !hasCurrent {
				if matchedGroup.Now != "" && !isBuiltInPseudoNode(matchedGroup.Now) {
					targetNode = matchedGroup.Now
				} else if len(matchedGroup.Nodes) > 0 {
					targetNode = matchedGroup.Nodes[0].Name
				}
			}
			if targetNode != "" {
				prof.SelectedNode = targetNode
			}
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if targetMode != "select" || prevStrategy != "select" || targetNode == "" {
				if err := s.restartCore(ctx); err != nil {
					return nil, err
				}
			} else {
				if err := s.applySelection(ctx, groupName, targetNode); err != nil {
					return nil, err
				}
			}
		}
		return s.Status(ctx), nil

	case "proxySaveCustomGroup":
		gName := strings.TrimSpace(p.Name)
		if gName == "" {
			return nil, errors.New("分组名称不能为空")
		}
		if gName == takStrategyGroupName || strings.EqualFold(gName, "GLOBAL") {
			return nil, errors.New("该分组名称为系统保留名称，请换一个")
		}
		cleanNodes := filterValidProxyNodes(p.Nodes, nil)
		if len(cleanNodes) == 0 {
			return nil, errors.New("请至少选择一个节点加入分组")
		}
		gType := normalizeProxyStrategy(p.Type)
		gInterval := normalizeFailoverInterval(p.Interval, gType)

		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("请先导入并选择一个代理配置")
		}
		// Reject duplicate custom group name for another ID.
		for _, cg := range prof.CustomGroups {
			if cg.ID != p.ID && strings.EqualFold(strings.TrimSpace(cg.Name), gName) {
				s.mu.Unlock()
				return nil, fmt.Errorf("已存在同名自建分组「%s」", gName)
			}
		}
		oldName := ""
		if p.ID != "" {
			updated := false
			for i := range prof.CustomGroups {
				if prof.CustomGroups[i].ID == p.ID {
					oldName = prof.CustomGroups[i].Name
					prof.CustomGroups[i].Name = gName
					prof.CustomGroups[i].Type = gType
					prof.CustomGroups[i].Interval = gInterval
					if p.Icon != nil {
						prof.CustomGroups[i].Icon = strings.TrimSpace(*p.Icon)
					}
					prof.CustomGroups[i].Nodes = cleanNodes
					updated = true
					break
				}
			}
			if !updated {
				s.mu.Unlock()
				return nil, errors.New("要编辑的自建分组不存在")
			}
			if oldName != "" && oldName != gName {
				for i, n := range prof.GroupOrder {
					if n == oldName {
						prof.GroupOrder[i] = gName
					}
				}
				if prof.SelectedGroup == oldName {
					prof.SelectedGroup = gName
				}
			}
			// Keep outer active strategy synchronized when editing the active custom group.
			if prof.SelectedGroup == gName {
				prof.StrategyMode = gType
				prof.FailoverInterval = gInterval
				if gType != "select" {
					prof.SelectedNode = ""
				}
			}
		} else {
			iconVal := ""
			if p.Icon != nil {
				iconVal = strings.TrimSpace(*p.Icon)
			}
			newGroup := ProxyCustomGroup{
				ID:       "cg-" + randomHexToken(5),
				Name:     gName,
				Type:     gType,
				Interval: gInterval,
				Icon:     iconVal,
				Nodes:    cleanNodes,
			}
			prof.CustomGroups = append(prof.CustomGroups, newGroup)
			if !slices.Contains(prof.GroupOrder, gName) {
				prof.GroupOrder = append([]string{gName}, prof.GroupOrder...)
			}
			if prof.SelectedGroup == "" {
				prof.SelectedGroup = gName
				prof.StrategyMode = gType
				prof.FailoverInterval = gInterval
				if gType != "select" {
					prof.SelectedNode = ""
				}
			}
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxyDeleteCustomGroup":
		id := strings.TrimSpace(p.ID)
		if id == "" {
			return nil, errors.New("缺少分组 ID")
		}
		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		idx := slices.IndexFunc(prof.CustomGroups, func(cg ProxyCustomGroup) bool { return cg.ID == id })
		if idx < 0 {
			s.mu.Unlock()
			return nil, errors.New("自建分组不存在")
		}
		removedName := prof.CustomGroups[idx].Name
		prof.CustomGroups = slices.Delete(prof.CustomGroups, idx, idx+1)
		prof.GroupOrder = slices.DeleteFunc(prof.GroupOrder, func(n string) bool { return n == removedName })
		if prof.SelectedGroup == removedName {
			prof.SelectedGroup = ""
		}
		enabled := s.state.Enabled
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if enabled {
			if err := s.restartCore(ctx); err != nil {
				return nil, err
			}
		}
		return s.Status(ctx), nil

	case "proxyReorderGroups":
		s.mu.Lock()
		prof := s.activeProfileLocked()
		if prof == nil {
			s.mu.Unlock()
			return nil, errors.New("配置不存在")
		}
		seen := map[string]bool{}
		clean := make([]string, 0, len(p.Order))
		for _, rawName := range p.Order {
			name := strings.TrimSpace(rawName)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			clean = append(clean, name)
		}
		prof.GroupOrder = clean
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return s.Status(ctx), nil

	case "proxyTestDelay":
		if running, _ := s.runner.Running(); !running {
			return nil, errors.New("内置代理未运行")
		}
		delay := s.testSingleDelay(ctx, strings.TrimSpace(p.Node))
		return map[string]any{"node": p.Node, "delay": delay}, nil

	case "proxyTestGroup":
		if running, _ := s.runner.Running(); !running {
			return nil, errors.New("内置代理未运行")
		}
		groups, _, _, err := s.fetchGroups(ctx)
		if err != nil {
			return nil, err
		}
		var targets []string
		for _, g := range groups {
			if g.Name == p.Group || p.Group == "" {
				for _, n := range g.Nodes {
					targets = append(targets, n.Name)
				}
				if p.Group != "" {
					break
				}
			}
		}
		results := make(map[string]int, len(targets))
		var rmu sync.Mutex
		sem := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for _, node := range targets {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				d := s.testSingleDelay(ctx, name)
				rmu.Lock()
				results[name] = d
				rmu.Unlock()
			}(node)
		}
		wg.Wait()
		return map[string]any{"delays": results}, nil

	case "proxyCheckEgress":
		return s.CheckEgress(ctx), nil

	case "proxySpeedtestStart":
		var opts ProxySpeedtestOptions
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &opts)
		}
		proxyURL := s.ActiveProxyURL()
		s.mu.Lock()
		profName, nodeName := "", s.effectiveNode
		if prof := s.activeProfileLocked(); prof != nil {
			profName = prof.Name
			if nodeName == "" {
				nodeName = prof.SelectedNode
			}
		}
		s.mu.Unlock()
		return s.speedtest.Start(proxyURL, profName, nodeName, opts)

	case "proxySpeedtestStop":
		return s.speedtest.Stop(), nil

	case "proxySpeedtestStatus":
		return s.speedtest.Status(), nil

	case "proxyTrafficRealtime":
		var req struct {
			WindowSeconds int `json:"windowSeconds"`
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &req)
		}
		return s.monitor.Realtime(req.WindowSeconds), nil

	case "proxyTrafficSummary":
		var req TrafficSummaryQuery
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &req)
		}
		return s.monitor.Summary(req), nil

	case "proxyTrafficClear":
		s.monitor.ClearHistory()
		return map[string]bool{"ok": true}, nil

	default:
		return nil, fmt.Errorf("未知代理请求 %q", method)
	}
}

func (s *ProxyService) resolveGroupStrategyLocked(prof *ProxyProfile, groupName string) (string, int) {
	for _, cg := range prof.CustomGroups {
		if strings.TrimSpace(cg.Name) == groupName {
			mode := normalizeProxyStrategy(cg.Type)
			return mode, normalizeFailoverInterval(cg.Interval, mode)
		}
	}
	if ov, ok := prof.GroupOverrides[groupName]; ok && strings.TrimSpace(ov.Type) != "" {
		mode := normalizeProxyStrategy(ov.Type)
		return mode, normalizeFailoverInterval(ov.Interval, mode)
	}
	return "select", 60
}

func (s *ProxyService) setGroupStrategyLocked(prof *ProxyProfile, groupName, mode string, interval int, icon *string) (string, int) {
	for i := range prof.CustomGroups {
		if strings.TrimSpace(prof.CustomGroups[i].Name) == groupName {
			effMode := normalizeProxyStrategy(prof.CustomGroups[i].Type)
			if mode != "" {
				effMode = normalizeProxyStrategy(mode)
				prof.CustomGroups[i].Type = effMode
			}
			effInterval := prof.CustomGroups[i].Interval
			if interval > 0 {
				effInterval = normalizeFailoverInterval(interval, effMode)
				prof.CustomGroups[i].Interval = effInterval
			} else {
				effInterval = normalizeFailoverInterval(effInterval, effMode)
			}
			if icon != nil {
				prof.CustomGroups[i].Icon = strings.TrimSpace(*icon)
			}
			return effMode, effInterval
		}
	}
	if prof.GroupOverrides == nil {
		prof.GroupOverrides = make(map[string]ProxyGroupOverride)
	}
	ov := prof.GroupOverrides[groupName]
	effMode := "select"
	if strings.TrimSpace(ov.Type) != "" {
		effMode = normalizeProxyStrategy(ov.Type)
	}
	if mode != "" {
		effMode = normalizeProxyStrategy(mode)
		ov.Type = effMode
	}
	effInterval := ov.Interval
	if interval > 0 {
		effInterval = normalizeFailoverInterval(interval, effMode)
		ov.Interval = effInterval
	} else {
		effInterval = normalizeFailoverInterval(effInterval, effMode)
	}
	if icon != nil {
		ov.Icon = strings.TrimSpace(*icon)
	}
	prof.GroupOverrides[groupName] = ov
	return effMode, effInterval
}
