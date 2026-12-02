//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"telegramarchivekit/internal/platform"
)

type ProxyProfile struct {
	ID            string                 `json:"id"`
	Name          string                 `json:"name"`
	URL           string                 `json:"url,omitempty"`
	Source        string                 `json:"source"` // subscription | file
	UpdatedAt     int64                  `json:"updatedAt"`
	Usage         ProxySubscriptionUsage `json:"usage"`
	NodeCount     int                    `json:"nodeCount"`
	SelectedGroup string                 `json:"selectedGroup,omitempty"`
	SelectedNode  string                 `json:"selectedNode,omitempty"`
	LastError     string                 `json:"lastError,omitempty"`
}

type proxyDiskState struct {
	Version              int            `json:"version"`
	Enabled              bool           `json:"enabled"`
	InterfaceMode        string         `json:"interfaceMode"` // auto | manual | system
	InterfaceName        string         `json:"interfaceName,omitempty"`
	SubscriptionUseProxy bool           `json:"subscriptionUseProxy"`
	ActiveProfileID      string         `json:"activeProfileId,omitempty"`
	Profiles             []ProxyProfile `json:"profiles"`
}

type ProxyNodeDTO struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Delay int    `json:"delay"` // 0 = untested, -1 = timeout/failed, >0 = ms
}

type ProxyGroupDTO struct {
	Name  string         `json:"name"`
	Type  string         `json:"type"`
	Now   string         `json:"now"`
	Nodes []ProxyNodeDTO `json:"nodes"`
}

type ProxySummaryDTO struct {
	Enabled       bool   `json:"enabled"`
	Running       bool   `json:"running"`
	ProfileName   string `json:"profileName,omitempty"`
	NodeName      string `json:"nodeName,omitempty"`
	Delay         int    `json:"delay,omitempty"`
	InterfaceName string `json:"interfaceName,omitempty"`
	MixedPort     int    `json:"mixedPort,omitempty"`
	CoreInstalled bool   `json:"coreInstalled"`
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
	ActiveProfileID      string              `json:"activeProfileId,omitempty"`
	ActiveProfileName    string              `json:"activeProfileName,omitempty"`
	ActiveNode           string              `json:"activeNode,omitempty"`
	ActiveGroup          string              `json:"activeGroup,omitempty"`
	Profiles             []ProxyProfile      `json:"profiles"`
	Groups               []ProxyGroupDTO     `json:"groups"`
	LastError            string              `json:"lastError,omitempty"`
}

type ProxyEgressDTO struct {
	OK            bool   `json:"ok"`
	IP            string `json:"ip,omitempty"`
	Country       string `json:"country,omitempty"`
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

	mu          sync.Mutex
	state       proxyDiskState
	runner      *mihomoRunner
	delays      map[string]int
	lastError   string
	resolvedNIC string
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
		state: proxyDiskState{
			Version:       1,
			InterfaceMode: "auto",
			Profiles:      []ProxyProfile{},
		},
	}
	s.load()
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
		if d, ok := s.delays[p.SelectedNode]; ok && d > 0 {
			out.Delay = d
		}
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
	_, nic := s.resolveInterfaceLocked()
	s.mu.Unlock()

	rawYAML, err := os.ReadFile(s.profileFilePath(profileID))
	if err != nil {
		return fmt.Errorf("无法读取配置文件：%w", err)
	}
	if _, err := s.runner.Start(ctx, corePath, s.workDir, rawYAML, nic); err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.mu.Unlock()
		return err
	}

	s.mu.Lock()
	s.lastError = ""
	s.delays = make(map[string]int)
	s.mu.Unlock()

	// Restore remembered node or auto-select the first valid node in GLOBAL.
	groups, err := s.fetchGroups(ctx)
	if err == nil && len(groups) > 0 {
		targetGroup := selectedGroup
		targetNode := selectedNode
		if !s.nodeExistsInGroups(groups, targetNode) {
			targetGroup, targetNode = pickInitialGroupAndNode(groups, targetGroup)
		}
		if targetNode != "" {
			_ = s.applySelection(ctx, targetGroup, targetNode)
		}
	}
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
	s.mu.Unlock()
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

func (s *ProxyService) fetchGroups(ctx context.Context) ([]ProxyGroupDTO, error) {
	if running, _ := s.runner.Running(); !running {
		return []ProxyGroupDTO{}, nil
	}
	data, err := s.runner.apiRequest(ctx, http.MethodGet, "/proxies", nil)
	if err != nil {
		return nil, err
	}
	var parsed mihomoProxiesResp
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	s.mu.Lock()
	delayMap := make(map[string]int, len(s.delays))
	for k, v := range s.delays {
		delayMap[k] = v
	}
	activeNode := ""
	if p := s.activeProfileLocked(); p != nil {
		activeNode = p.SelectedNode
	}
	s.mu.Unlock()

	if g, ok := parsed.Proxies["GLOBAL"]; ok && g.Now != "" {
		activeNode = g.Now
	}

	// Preserve subscription group order by checking GLOBAL.All first.
	var groupOrder []string
	seen := map[string]bool{}
	if global, ok := parsed.Proxies["GLOBAL"]; ok {
		for _, name := range global.All {
			if p, exists := parsed.Proxies[name]; exists && len(p.All) > 0 {
				if !seen[name] {
					seen[name] = true
					groupOrder = append(groupOrder, name)
				}
			}
		}
	}
	for name, p := range parsed.Proxies {
		if name == "GLOBAL" || len(p.All) == 0 || seen[name] {
			continue
		}
		seen[name] = true
		groupOrder = append(groupOrder, name)
	}

	out := make([]ProxyGroupDTO, 0, len(groupOrder))
	for _, gName := range groupOrder {
		gp := parsed.Proxies[gName]
		nodes := make([]ProxyNodeDTO, 0, len(gp.All))
		for _, nodeName := range gp.All {
			np, ok := parsed.Proxies[nodeName]
			if !ok {
				continue
			}
			// Hide built-in pseudo-nodes that would bypass proxy.
			upper := strings.ToUpper(strings.TrimSpace(nodeName))
			if upper == "DIRECT" || upper == "REJECT" || upper == "REJECT-DROP" || upper == "PASS" {
				continue
			}
			d := delayMap[nodeName]
			if d == 0 && len(np.History) > 0 {
				d = np.History[len(np.History)-1].Delay
			}
			nodes = append(nodes, ProxyNodeDTO{
				Name:  nodeName,
				Type:  np.Type,
				Delay: d,
			})
		}
		if len(nodes) == 0 {
			continue
		}
		nowVal := gp.Now
		if activeNode != "" && slices.ContainsFunc(nodes, func(n ProxyNodeDTO) bool { return n.Name == activeNode }) {
			nowVal = activeNode
		}
		out = append(out, ProxyGroupDTO{
			Name:  gName,
			Type:  gp.Type,
			Now:   nowVal,
			Nodes: nodes,
		})
	}

	// Fallback: if subscription had only raw nodes and no groups, expose GLOBAL.
	if len(out) == 0 {
		if global, ok := parsed.Proxies["GLOBAL"]; ok {
			nodes := make([]ProxyNodeDTO, 0, len(global.All))
			for _, nodeName := range global.All {
				upper := strings.ToUpper(strings.TrimSpace(nodeName))
				if upper == "DIRECT" || upper == "REJECT" || upper == "PASS" {
					continue
				}
				np := parsed.Proxies[nodeName]
				nodes = append(nodes, ProxyNodeDTO{
					Name:  nodeName,
					Type:  np.Type,
					Delay: delayMap[nodeName],
				})
			}
			if len(nodes) > 0 {
				out = append(out, ProxyGroupDTO{
					Name:  "全部节点",
					Type:  "Selector",
					Now:   global.Now,
					Nodes: nodes,
				})
			}
		}
	}
	return out, nil
}

func (s *ProxyService) Status(ctx context.Context) ProxyStatusDTO {
	corePath, coreVer := findMihomoCore()
	running, port := s.runner.Running()
	groups, _ := s.fetchGroups(ctx)

	s.mu.Lock()
	ifaces, resolvedNIC := s.resolveInterfaceLocked()
	profiles := slices.Clone(s.state.Profiles)
	activeID := s.state.ActiveProfileID
	activeName, activeNode, activeGroup := "", "", ""
	if p := s.activeProfileLocked(); p != nil {
		activeName = p.Name
		activeNode = p.SelectedNode
		activeGroup = p.SelectedGroup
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
		ActiveProfileID:      activeID,
		ActiveProfileName:    activeName,
		ActiveNode:           activeNode,
		ActiveGroup:          activeGroup,
		Profiles:             profiles,
		Groups:               groups,
		LastError:            s.lastError,
	}
	s.mu.Unlock()
	if out.Interfaces == nil {
		out.Interfaces = []ProxyInterfaceDTO{}
	}
	if out.Groups == nil {
		out.Groups = []ProxyGroupDTO{}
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
	client := proxyAwareHTTPClient(rawProxy, 25*time.Second)
	if !useProxy {
		client.Transport = &http.Transport{Proxy: nil}
	}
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
	testURL := "https://www.gstatic.com/generate_204"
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

	endpoints := []string{
		"https://api.ip.sb/geoip",
		"https://ipwho.is/",
		"https://ipinfo.io/json",
	}
	var lastErr error
	for _, ep := range endpoints {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "TelegramArchiveKit/5.0.0")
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
		if ip == "" {
			continue
		}
		country, _ := m["country"].(string)
		if country == "" {
			country, _ = m["country_code"].(string)
		}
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
		return ProxyEgressDTO{
			OK:            true,
			IP:            ip,
			Country:       country,
			Region:        region,
			City:          city,
			Org:           org,
			LatencyMs:     int(time.Since(start).Milliseconds()),
			TelegramMs:    tgMs,
			InterfaceName: nic,
			NodeName:      nodeName,
		}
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

func (s *ProxyService) RPC(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var p struct {
		ID                   string `json:"id"`
		Name                 string `json:"name"`
		URL                  string `json:"url"`
		Path                 string `json:"path"`
		Enabled              *bool  `json:"enabled"`
		InterfaceMode        string `json:"interfaceMode"`
		InterfaceName        string `json:"interfaceName"`
		SubscriptionUseProxy *bool  `json:"subscriptionUseProxy"`
		UseProxy             *bool  `json:"useProxy"`
		Group                string `json:"group"`
		Node                 string `json:"node"`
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
		if strings.TrimSpace(p.Node) == "" {
			return nil, errors.New("请选择有效的节点")
		}
		if running, _ := s.runner.Running(); !running {
			return nil, errors.New("内置代理未运行，请先开启代理开关")
		}
		if err := s.applySelection(ctx, strings.TrimSpace(p.Group), strings.TrimSpace(p.Node)); err != nil {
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
		groups, err := s.fetchGroups(ctx)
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

	default:
		return nil, fmt.Errorf("未知代理请求 %q", method)
	}
}
