package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v2"
)

type ProxySubscriptionUsage struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

func parseSubscriptionUserInfo(header string) ProxySubscriptionUsage {
	var usage ProxySubscriptionUsage
	for _, part := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			usage.Upload = n
		case "download":
			usage.Download = n
		case "total":
			usage.Total = n
		case "expire":
			usage.Expire = n
		}
	}
	return usage
}

const (
	takStrategyGroupName  = "__TAK_STRATEGY__"
	defaultProxyHealthURL = "https://www.gstatic.com/generate_204"
)

type ProxyCustomGroup struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"` // select | fallback | url-test | load-balance
	Interval int      `json:"interval,omitempty"`
	Icon     string   `json:"icon,omitempty"`
	Nodes    []string `json:"nodes"`
}

type ProxyGroupOverride struct {
	Type     string `json:"type,omitempty"` // select | fallback | url-test | load-balance
	Interval int    `json:"interval,omitempty"`
	Icon     string `json:"icon,omitempty"`
}

func mihomoTypeToStrategy(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "fallback":
		return "fallback"
	case "urltest", "url-test":
		return "url-test"
	case "loadbalance", "load-balance":
		return "load-balance"
	default:
		return "select"
	}
}

func normalizeProxyStrategy(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "fallback", "url-test", "load-balance", "select":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "select"
	}
}

func normalizeFailoverInterval(sec int, mode string) int {
	if sec <= 0 {
		if mode == "fallback" {
			return 60
		}
		return 120
	}
	if sec < 15 {
		return 15
	}
	if sec > 600 {
		return 600
	}
	return sec
}

type mihomoRuntimeOptions struct {
	MixedPort        int
	ControllerPort   int
	Secret           string
	InterfaceName    string
	CustomGroups     []ProxyCustomGroup
	GroupOverrides   map[string]ProxyGroupOverride
	StrategyMode     string
	StrategyGroup    string
	PreferredNode    string
	FailoverInterval int
	DelayTestURL     string
}

func normalizeDelayTestURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return defaultProxyHealthURL
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return defaultProxyHealthURL
	}
	return u
}

type parsedClashSummary struct {
	NodeCount    int
	DefaultGroup string
	FirstNode    string
}

// normalizeYAMLBytes strips UTF-8 BOM and decodes base64 if a provider returned
// an encoded Clash YAML body.
func normalizeClashYAML(raw []byte) ([]byte, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("订阅内容为空")
	}
	var probe map[string]any
	if err := yaml.Unmarshal(trimmed, &probe); err == nil && hasClashProxies(probe) {
		return trimmed, nil
	}
	// Some providers wrap Clash YAML in base64.
	cleanB64 := strings.Join(strings.Fields(string(trimmed)), "")
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := enc.DecodeString(cleanB64)
		if err != nil || len(decoded) == 0 {
			continue
		}
		decoded = bytes.TrimPrefix(bytes.TrimSpace(decoded), []byte{0xEF, 0xBB, 0xBF})
		var probe2 map[string]any
		if yaml.Unmarshal(decoded, &probe2) == nil && hasClashProxies(probe2) {
			return decoded, nil
		}
	}
	return nil, errors.New("订阅不是有效的 Clash / Mihomo YAML 配置（未发现 proxies 或 proxy-providers）")
}

func hasClashProxies(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	if p, ok := doc["proxies"]; ok && p != nil {
		if list, ok := p.([]any); ok && len(list) > 0 {
			return true
		}
	}
	if pp, ok := doc["proxy-providers"]; ok && pp != nil {
		if m, ok := pp.(map[any]any); ok && len(m) > 0 {
			return true
		}
		if m, ok := pp.(map[string]any); ok && len(m) > 0 {
			return true
		}
	}
	return false
}

func inspectClashYAML(raw []byte) (parsedClashSummary, error) {
	clean, err := normalizeClashYAML(raw)
	if err != nil {
		return parsedClashSummary{}, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(clean, &doc); err != nil {
		return parsedClashSummary{}, fmt.Errorf("解析 Clash 配置失败：%w", err)
	}
	var out parsedClashSummary
	if list, ok := doc["proxies"].([]any); ok {
		out.NodeCount = len(list)
		for _, item := range list {
			if name := yamlFieldString(item, "name"); name != "" {
				out.FirstNode = name
				break
			}
		}
	}
	if groups, ok := doc["proxy-groups"].([]any); ok {
		for _, item := range groups {
			typ := strings.ToLower(yamlFieldString(item, "type"))
			name := yamlFieldString(item, "name")
			if typ == "select" && name != "" {
				out.DefaultGroup = name
				break
			}
		}
		if out.DefaultGroup == "" {
			for _, item := range groups {
				if name := yamlFieldString(item, "name"); name != "" {
					out.DefaultGroup = name
					break
				}
			}
		}
	}
	if out.DefaultGroup == "" {
		out.DefaultGroup = "选择节点"
	}
	return out, nil
}

func yamlFieldString(v any, key string) string {
	switch m := v.(type) {
	case map[any]any:
		if val, ok := m[key]; ok {
			return strings.TrimSpace(fmt.Sprint(val))
		}
	case map[string]any:
		if val, ok := m[key]; ok {
			return strings.TrimSpace(fmt.Sprint(val))
		}
	}
	return ""
}

// buildMihomoRuntimeConfig rewrites an untrusted airport Clash YAML into an
// isolated localhost-only Mihomo runtime configuration:
//   - No system proxy, no TUN, no LAN exposure, no external GeoIP/GeoSite downloads.
//   - Global mode so selecting any node routes 100% of TAK traffic through it.
//   - Optional interface-name binding (Windows IP_UNICAST_IF) + direct physical
//     DNS so TAK's outbound proxy sockets bypass external FlClash TUN routes.
func buildMihomoRuntimeConfig(raw []byte, opts mihomoRuntimeOptions) ([]byte, error) {
	clean, err := normalizeClashYAML(raw)
	if err != nil {
		return nil, err
	}
	if opts.MixedPort <= 0 || opts.ControllerPort <= 0 {
		return nil, errors.New("代理运行端口配置无效")
	}
	var doc map[string]any
	if err := yaml.Unmarshal(clean, &doc); err != nil {
		return nil, fmt.Errorf("解析 Clash 配置失败：%w", err)
	}

	// Remove host-level or conflicting settings from upstream subscriptions.
	for _, k := range []string{
		"port", "socks-port", "redir-port", "tproxy-port",
		"tun", "ebpf", "external-ui", "external-ui-url", "external-ui-name",
		"rules", "rule-providers", "sub-rules", "script", "listeners",
		"routing-mark", "interface-name", "geodata-mode", "geox-url",
		"geo-auto-update", "geo-update-interval", "profile",
	} {
		delete(doc, k)
	}

	// Collect all valid leaf proxy names in subscription order.
	var allLeafNodes []string
	validLeafSet := map[string]bool{}
	if proxies, ok := doc["proxies"].([]any); ok {
		for _, item := range proxies {
			if name := yamlFieldString(item, "name"); name != "" && !validLeafSet[name] {
				validLeafSet[name] = true
				allLeafNodes = append(allLeafNodes, name)
			}
		}
	}

	// Ensure at least one selector group exists for the UI when subscriptions
	// contain only a raw proxies list.
	var existingGroups []any
	if groups, ok := doc["proxy-groups"].([]any); ok && len(groups) > 0 {
		existingGroups = groups
	} else if len(allLeafNodes) > 0 {
		existingGroups = []any{
			map[string]any{
				"name":    "选择节点",
				"type":    "select",
				"proxies": allLeafNodes,
			},
		}
	}

	// Build valid target set: all leaf nodes + all upstream group names + all custom group names.
	// This allows custom groups to cleanly nest other proxy groups (e.g., a fallback group
	// referencing url-test / select sub-groups) while each sub-group keeps its own independent strategy.
	validTargetSet := make(map[string]bool, len(validLeafSet)+len(existingGroups)+len(opts.CustomGroups))
	for k := range validLeafSet {
		validTargetSet[k] = true
	}
	upstreamEdges := make(map[string][]string, len(existingGroups))
	for _, g := range existingGroups {
		if gName := yamlFieldString(g, "name"); gName != "" && gName != takStrategyGroupName && !strings.EqualFold(gName, "GLOBAL") {
			validTargetSet[gName] = true
			upstreamEdges[gName] = yamlStringSlice(g, "proxies")
		}
	}
	for _, cg := range opts.CustomGroups {
		if gName := strings.TrimSpace(cg.Name); gName != "" && gName != takStrategyGroupName && !strings.EqualFold(gName, "GLOBAL") {
			validTargetSet[gName] = true
		}
	}

	// Inject user-defined custom groups into proxy-groups (replacing any upstream
	// group with the exact same name) with cycle protection across group references.
	customNames := map[string]bool{}
	activeEdges := make(map[string][]string, len(upstreamEdges)+len(opts.CustomGroups))
	for k, v := range upstreamEdges {
		activeEdges[k] = v
	}
	var injectedGroups []any
	for _, cg := range opts.CustomGroups {
		gName := strings.TrimSpace(cg.Name)
		if gName == "" || gName == takStrategyGroupName || strings.EqualFold(gName, "GLOBAL") {
			continue
		}
		rawCandidates := filterValidProxyNodes(cg.Nodes, validTargetSet)
		nodes := make([]string, 0, len(rawCandidates))
		for _, target := range rawCandidates {
			if target == gName {
				continue
			}
			if !validLeafSet[target] && groupReaches(target, gName, activeEdges) {
				continue
			}
			nodes = append(nodes, target)
		}
		if len(nodes) == 0 {
			continue
		}
		activeEdges[gName] = nodes
		gType := normalizeProxyStrategy(cg.Type)
		gm := buildMihomoGroupMap(gName, gType, nodes, cg.Interval, true, opts.DelayTestURL)
		injectedGroups = append(injectedGroups, gm)
		customNames[gName] = true
	}

	mergedGroups := make([]any, 0, len(injectedGroups)+len(existingGroups)+1)
	mergedGroups = append(mergedGroups, injectedGroups...)
	for _, g := range existingGroups {
		gName := yamlFieldString(g, "name")
		if gName == "" || gName == takStrategyGroupName || customNames[gName] {
			continue
		}
		if ov, hasOv := opts.GroupOverrides[gName]; hasOv && strings.TrimSpace(ov.Type) != "" {
			applyUpstreamGroupOverride(g, ov, opts.DelayTestURL)
		} else {
			// Keep upstream auto-probe groups lazy so unused groups do not fire
			// continuous background health-check storms across all subscription nodes.
			markUpstreamAutoGroupLazy(g)
		}
		mergedGroups = append(mergedGroups, g)
	}

	// If an automatic strategy mode (fallback / url-test / load-balance) is active,
	// synthesize the hidden __TAK_STRATEGY__ group so GLOBAL routes through it.
	strategyMode := normalizeProxyStrategy(opts.StrategyMode)
	if strategyMode != "select" {
		candidates := resolveStrategyCandidates(mergedGroups, opts.StrategyGroup, allLeafNodes, validLeafSet)
		if len(candidates) > 0 {
			if strategyMode == "fallback" && strings.TrimSpace(opts.PreferredNode) != "" {
				pref := strings.TrimSpace(opts.PreferredNode)
				for i, n := range candidates {
					if n == pref {
						if i > 0 {
							reordered := make([]string, 0, len(candidates))
							reordered = append(reordered, pref)
							reordered = append(reordered, candidates[:i]...)
							reordered = append(reordered, candidates[i+1:]...)
							candidates = reordered
						}
						break
					}
				}
			}
			mergedGroups = append(mergedGroups, buildMihomoGroupMap(
				takStrategyGroupName,
				strategyMode,
				candidates,
				opts.FailoverInterval,
				false,
				opts.DelayTestURL,
			))
		}
	}

	if len(mergedGroups) > 0 {
		doc["proxy-groups"] = mergedGroups
	}

	doc["mixed-port"] = opts.MixedPort
	doc["bind-address"] = "127.0.0.1"
	doc["allow-lan"] = false
	doc["mode"] = "global"
	doc["log-level"] = "warning"
	doc["ipv6"] = false
	doc["external-controller"] = fmt.Sprintf("127.0.0.1:%d", opts.ControllerPort)
	doc["secret"] = opts.Secret
	doc["find-process-mode"] = "off"
	doc["unified-delay"] = true
	doc["tcp-concurrent"] = true
	doc["tun"] = map[string]any{
		"enable": false,
	}

	dnsCfg := map[string]any{
		"enable":             true,
		"ipv6":               false,
		"enhanced-mode":      "redir-host",
		"default-nameserver": []string{"223.5.5.5", "119.29.29.29"},
		"nameserver":         []string{"223.5.5.5", "119.29.29.29"},
	}
	if nic := strings.TrimSpace(opts.InterfaceName); nic != "" {
		doc["interface-name"] = nic
		dnsCfg["proxy-server-nameserver"] = []string{"223.5.5.5", "119.29.29.29"}
		dnsCfg["direct-nameserver"] = []string{"223.5.5.5", "119.29.29.29"}
	}
	doc["dns"] = dnsCfg

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("生成运行态代理配置失败：%w", err)
	}
	return out, nil
}

func isBuiltInPseudoNode(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	return upper == "DIRECT" || upper == "REJECT" || upper == "REJECT-DROP" || upper == "PASS" || upper == "COMPATIBLE"
}

func filterValidProxyNodes(nodes []string, validLeafSet map[string]bool) []string {
	seen := make(map[string]bool, len(nodes))
	out := make([]string, 0, len(nodes))
	for _, raw := range nodes {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] || isBuiltInPseudoNode(name) {
			continue
		}
		if len(validLeafSet) > 0 && !validLeafSet[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func buildMihomoGroupMap(name, gType string, nodes []string, interval int, lazy bool, testURL string) map[string]any {
	gm := map[string]any{
		"name":    name,
		"type":    gType,
		"proxies": nodes,
	}
	if gType != "select" {
		gm["url"] = normalizeDelayTestURL(testURL)
		gm["interval"] = normalizeFailoverInterval(interval, gType)
		gm["timeout"] = 5000
		gm["lazy"] = lazy
	}
	if gType == "url-test" {
		gm["tolerance"] = 50
	}
	if gType == "load-balance" {
		gm["strategy"] = "consistent-hashing"
	}
	return gm
}

func markUpstreamAutoGroupLazy(g any) {
	typ := strings.ToLower(strings.TrimSpace(yamlFieldString(g, "type")))
	if typ != "url-test" && typ != "fallback" && typ != "load-balance" {
		return
	}
	switch m := g.(type) {
	case map[any]any:
		m["lazy"] = true
	case map[string]any:
		m["lazy"] = true
	}
}

func applyUpstreamGroupOverride(g any, ov ProxyGroupOverride, testURL string) {
	gType := normalizeProxyStrategy(ov.Type)
	interval := normalizeFailoverInterval(ov.Interval, gType)
	healthURL := normalizeDelayTestURL(testURL)
	apply := func(set func(string, any), del func(string), get func(string) string) {
		set("type", gType)
		if gType == "select" {
			for _, k := range []string{"url", "interval", "timeout", "tolerance", "strategy", "lazy"} {
				del(k)
			}
			return
		}
		if strings.TrimSpace(testURL) != "" || strings.TrimSpace(get("url")) == "" {
			set("url", healthURL)
		}
		set("interval", interval)
		set("timeout", 5000)
		set("lazy", true)
		switch gType {
		case "url-test":
			set("tolerance", 50)
			del("strategy")
		case "load-balance":
			set("strategy", "consistent-hashing")
			del("tolerance")
		default:
			del("tolerance")
			del("strategy")
		}
	}
	switch m := g.(type) {
	case map[any]any:
		apply(
			func(k string, v any) { m[k] = v },
			func(k string) { delete(m, k) },
			func(k string) string { return yamlFieldString(m, k) },
		)
	case map[string]any:
		apply(
			func(k string, v any) { m[k] = v },
			func(k string) { delete(m, k) },
			func(k string) string { return yamlFieldString(m, k) },
		)
	}
}

func yamlStringSlice(v any, key string) []string {
	var raw any
	switch m := v.(type) {
	case map[any]any:
		raw = m[key]
	case map[string]any:
		raw = m[key]
	}
	switch s := raw.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str := strings.TrimSpace(fmt.Sprint(item)); str != "" {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func groupReaches(start, goal string, edges map[string][]string) bool {
	if start == goal {
		return true
	}
	visited := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range edges[cur] {
			if next == goal {
				return true
			}
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

func resolveStrategyCandidates(groups []any, targetGroup string, allLeafNodes []string, validLeafSet map[string]bool) []string {
	groupMap := map[string][]string{}
	for _, g := range groups {
		name := yamlFieldString(g, "name")
		if name != "" {
			groupMap[name] = yamlStringSlice(g, "proxies")
		}
	}
	// Preserve direct child entries (including nested sub-groups!) so every
	// referenced sub-group keeps its own independent strategy (e.g., url-test
	// or select) instead of being flattened into raw leaf nodes.
	var out []string
	seen := map[string]bool{}
	if targetGroup != "" {
		if items, ok := groupMap[targetGroup]; ok {
			for _, item := range items {
				if isBuiltInPseudoNode(item) || item == targetGroup || item == takStrategyGroupName || seen[item] {
					continue
				}
				if validLeafSet[item] {
					seen[item] = true
					out = append(out, item)
				} else if _, isSubGroup := groupMap[item]; isSubGroup {
					seen[item] = true
					out = append(out, item)
				}
			}
		}
	}
	if len(out) == 0 && len(allLeafNodes) > 0 {
		out = append(out, allLeafNodes...)
	}
	return out
}
