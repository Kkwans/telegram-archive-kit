//go:build windows

package main

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v2"
)

func TestParseSubscriptionUserInfo(t *testing.T) {
	u := parseSubscriptionUserInfo("upload=12345; download=67890; total=1099511627776; expire=1800000000")
	if u.Upload != 12345 || u.Download != 67890 || u.Total != 1099511627776 || u.Expire != 1800000000 {
		t.Fatalf("unexpected usage: %+v", u)
	}
}

func TestSelectPhysicalInterfaceSkipsVirtualAndFlClashTun(t *testing.T) {
	candidates := []netAdapterCandidate{
		{Name: "VMware Network Adapter VMnet1", Description: "VMware Virtual Ethernet Adapter", Index: 23, IfType: ifTypeEthernetCsmacd, IPv4: "192.168.10.1", HasGateway: false, OperUp: true},
		{Name: "Tailscale", Description: "Tailscale Tunnel", Index: 3, IfType: ifTypePropVirtual, IPv4: "100.64.0.1", HasGateway: false, OperUp: true},
		{Name: "FlClash", Description: "Meta Tunnel", Index: 57, IfType: ifTypePropVirtual, IPv4: "198.18.0.1", HasGateway: true, OperUp: true},
		{Name: "WLAN", Description: "Intel(R) Wi-Fi 6E AX210 160MHz", Index: 5, IfType: ifTypeIEEE80211, IPv4: "192.168.5.100", HasGateway: true, OperUp: true},
	}
	list, preferred := selectPhysicalInterface(candidates)
	if preferred != "WLAN" {
		t.Fatalf("expected preferred physical NIC WLAN, got %q (list=%+v)", preferred, list)
	}
	for _, item := range list {
		if item.Name == "FlClash" && item.Physical {
			t.Fatalf("FlClash Meta Tunnel must not be marked physical")
		}
		if item.Name == "WLAN" && (!item.Physical || !item.Preferred) {
			t.Fatalf("WLAN must be marked physical and preferred: %+v", item)
		}
	}
}

func TestBuildMihomoRuntimeConfigIsolatesAndBindsInterface(t *testing.T) {
	raw := []byte(`
port: 7890
socks-port: 7891
allow-lan: true
mode: rule
tun:
  enable: true
  stack: system
proxies:
  - name: "日本S02 | IEPL"
    type: ss
    server: jp02.example.com
    port: 443
    cipher: aes-128-gcm
    password: secret
proxy-groups:
  - name: "选择节点"
    type: select
    proxies:
      - "日本S02 | IEPL"
rules:
  - "GEOIP,CN,DIRECT"
  - "MATCH,选择节点"
`)
	out, err := buildMihomoRuntimeConfig(raw, mihomoRuntimeOptions{
		MixedPort:      23456,
		ControllerPort: 23457,
		Secret:         "deadbeef",
		InterfaceName:  "WLAN",
	})
	if err != nil {
		t.Fatalf("buildMihomoRuntimeConfig failed: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("invalid generated YAML: %v", err)
	}
	if doc["mixed-port"] != 23456 {
		t.Fatalf("unexpected mixed-port: %v", doc["mixed-port"])
	}
	if doc["bind-address"] != "127.0.0.1" || doc["allow-lan"] != false {
		t.Fatalf("must bind localhost only: bind=%v lan=%v", doc["bind-address"], doc["allow-lan"])
	}
	if doc["mode"] != "global" {
		t.Fatalf("expected global mode, got %v", doc["mode"])
	}
	if doc["interface-name"] != "WLAN" {
		t.Fatalf("expected interface-name WLAN, got %v", doc["interface-name"])
	}
	if _, hasRules := doc["rules"]; hasRules {
		t.Fatalf("upstream rules must be stripped")
	}
	tunMap, ok := doc["tun"].(map[any]any)
	if !ok || tunMap["enable"] != false {
		t.Fatalf("tun.enable must be forced false, got %#v", doc["tun"])
	}
	if !strings.Contains(string(out), "proxy-server-nameserver") {
		t.Fatalf("expected direct proxy-server-nameserver for interface bypass")
	}
}

func TestNormalizeClashYAMLDecodesBase64AndSynthesizesGroup(t *testing.T) {
	raw := []byte("proxies:\n  - name: NodeA\n    type: ss\n    server: 1.2.3.4\n    port: 8388\n")
	encoded := []byte(base64.StdEncoding.EncodeToString(raw))
	out, err := buildMihomoRuntimeConfig(encoded, mihomoRuntimeOptions{
		MixedPort:      20001,
		ControllerPort: 20002,
		Secret:         "abc",
	})
	if err != nil {
		t.Fatalf("base64 clash yaml failed: %v", err)
	}
	if !strings.Contains(string(out), "选择节点") {
		t.Fatalf("expected synthesized default group when proxy-groups omitted")
	}
}

func TestBuildMihomoRuntimeConfigInjectsCustomGroupsAndFallbackStrategy(t *testing.T) {
	raw := []byte(`
proxies:
  - name: "JP-01"
    type: vless
    server: jp1.example.com
    port: 443
  - name: "JP-02"
    type: vless
    server: jp2.example.com
    port: 443
  - name: "SG-01"
    type: ss
    server: sg1.example.com
    port: 443
proxy-groups:
  - name: "选择节点"
    type: select
    proxies:
      - "JP-01"
      - "JP-02"
      - "SG-01"
`)
	out, err := buildMihomoRuntimeConfig(raw, mihomoRuntimeOptions{
		MixedPort:      23456,
		ControllerPort: 23457,
		Secret:         "secret",
		CustomGroups: []ProxyCustomGroup{
			{
				ID:       "cg-1",
				Name:     "日本主力组",
				Type:     "fallback",
				Interval: 60,
				Nodes:    []string{"JP-01", "JP-02", "NON-EXISTENT"},
			},
		},
		StrategyMode:     "fallback",
		StrategyGroup:    "日本主力组",
		PreferredNode:    "JP-02",
		FailoverInterval: 60,
	})
	if err != nil {
		t.Fatalf("buildMihomoRuntimeConfig failed: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("invalid yaml: %v", err)
	}
	groups, ok := doc["proxy-groups"].([]any)
	if !ok || len(groups) < 3 {
		t.Fatalf("expected custom + upstream + strategy groups, got %#v", doc["proxy-groups"])
	}
	var foundCustom, foundStrategy map[any]any
	for _, g := range groups {
		m, _ := g.(map[any]any)
		switch yamlFieldString(m, "name") {
		case "日本主力组":
			foundCustom = m
		case takStrategyGroupName:
			foundStrategy = m
		}
	}
	if foundCustom == nil {
		t.Fatalf("custom group 日本主力组 not injected")
	}
	customNodes := yamlStringSlice(foundCustom, "proxies")
	if len(customNodes) != 2 || customNodes[0] != "JP-01" || customNodes[1] != "JP-02" {
		t.Fatalf("unexpected custom group nodes: %#v", customNodes)
	}
	if foundStrategy == nil {
		t.Fatalf("strategy group %s not injected", takStrategyGroupName)
	}
	if yamlFieldString(foundStrategy, "type") != "fallback" {
		t.Fatalf("expected fallback strategy type, got %v", foundStrategy["type"])
	}
	if foundStrategy["interval"] != 60 {
		t.Fatalf("expected interval 60, got %v", foundStrategy["interval"])
	}
	stratNodes := yamlStringSlice(foundStrategy, "proxies")
	if len(stratNodes) != 2 || stratNodes[0] != "JP-02" || stratNodes[1] != "JP-01" {
		t.Fatalf("expected preferred node JP-02 first for fallback, got %#v", stratNodes)
	}
}

func TestBuildMihomoRuntimeConfigSupportsNestedCustomGroupsWithIndependentStrategies(t *testing.T) {
	raw := []byte(`
proxies:
  - name: "JP-01"
    type: vless
    server: jp1.example.com
    port: 443
  - name: "JP-02"
    type: vless
    server: jp2.example.com
    port: 443
  - name: "SG-01"
    type: ss
    server: sg1.example.com
    port: 443
proxy-groups:
  - name: "日本节点"
    type: url-test
    url: http://www.gstatic.com/generate_204
    interval: 300
    proxies:
      - "JP-01"
      - "JP-02"
  - name: "节点选择"
    type: select
    proxies:
      - "日本节点"
      - "SG-01"
`)
	out, err := buildMihomoRuntimeConfig(raw, mihomoRuntimeOptions{
		MixedPort:      23456,
		ControllerPort: 23457,
		Secret:         "secret",
		CustomGroups: []ProxyCustomGroup{
			{
				ID:       "cg-nested",
				Name:     "嵌套故障转移",
				Type:     "fallback",
				Interval: 60,
				Nodes:    []string{"日本节点", "SG-01", "嵌套故障转移"},
			},
		},
		StrategyMode:     "fallback",
		StrategyGroup:    "嵌套故障转移",
		FailoverInterval: 60,
	})
	if err != nil {
		t.Fatalf("buildMihomoRuntimeConfig failed: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("invalid yaml: %v", err)
	}
	groups, _ := doc["proxy-groups"].([]any)
	var customGrp, strategyGrp, jpGrp map[any]any
	for _, g := range groups {
		m, _ := g.(map[any]any)
		switch yamlFieldString(m, "name") {
		case "嵌套故障转移":
			customGrp = m
		case takStrategyGroupName:
			strategyGrp = m
		case "日本节点":
			jpGrp = m
		}
	}
	if customGrp == nil || strategyGrp == nil || jpGrp == nil {
		t.Fatalf("missing expected groups: custom=%v strategy=%v jp=%v", customGrp != nil, strategyGrp != nil, jpGrp != nil)
	}
	// Custom group keeps nested group "日本节点" and strips self-reference "嵌套故障转移".
	gotCustom := yamlStringSlice(customGrp, "proxies")
	if len(gotCustom) != 2 || gotCustom[0] != "日本节点" || gotCustom[1] != "SG-01" {
		t.Fatalf("unexpected nested custom group proxies: %#v", gotCustom)
	}
	// Strategy group preserves direct sub-group reference so 日本节点 retains independent url-test strategy!
	gotStrat := yamlStringSlice(strategyGrp, "proxies")
	if len(gotStrat) != 2 || gotStrat[0] != "日本节点" || gotStrat[1] != "SG-01" {
		t.Fatalf("strategy group flattened nested sub-group instead of preserving independent strategy: %#v", gotStrat)
	}
	if yamlFieldString(jpGrp, "type") != "url-test" {
		t.Fatalf("expected 日本节点 to retain url-test strategy, got %q", yamlFieldString(jpGrp, "type"))
	}
}

func TestExtractNodeMultiplierAndTrafficSummary(t *testing.T) {
	cases := map[string]float64{
		"🇸🇬新加坡01-0.1倍 | 电信联通推荐": 0.1,
		"🇯🇵日本S05 | 下载专用 | x0.01": 0.01,
		"🇭🇰香港IPLC 2x":             2,
		"🇺🇸美国洛杉矶 [1.5X]":          1.5,
		"🇸🇬AWS新加坡01 | 电信移动联通推荐":  1,
	}
	for name, want := range cases {
		if got := extractNodeMultiplier(name); got != want {
			t.Fatalf("extractNodeMultiplier(%q) = %v, want %v", name, got, want)
		}
	}

	tmp := t.TempDir()
	svc := NewProxyService(tmp, nil)
	defer svc.Close()

	nowMin := (time.Now().Unix() / 60) * 60
	svc.monitor.mu.Lock()
	svc.monitor.records["r1"] = &trafficBucketRecord{
		BucketTS: nowMin, Granularity: "m",
		ProfileID: "p1", ProfileName: "赔钱机场-长期", GroupName: "日本节点",
		NodeName: "🇯🇵日本东京02-0.1倍", Multiplier: 0.1,
		RawUp: 1000, RawDown: 9000, BilledUp: 100, BilledDown: 900,
	}
	svc.monitor.records["r2"] = &trafficBucketRecord{
		BucketTS: nowMin, Granularity: "m",
		ProfileID: "p2", ProfileName: "DMIT", GroupName: "美国节点",
		NodeName: "🇺🇸美国01 | 2x", Multiplier: 2.0,
		RawUp: 500, RawDown: 1500, BilledUp: 1000, BilledDown: 3000,
	}
	svc.monitor.mu.Unlock()

	sum := svc.monitor.Summary(TrafficSummaryQuery{Preset: "today"})
	if sum.RawTotal != 12000 || sum.BilledTotal != 5000 || sum.SavedBytes != 7000 {
		t.Fatalf("unexpected totals: raw=%d billed=%d saved=%d", sum.RawTotal, sum.BilledTotal, sum.SavedBytes)
	}
	if len(sum.ByProfile) != 2 || len(sum.ByNode) != 2 {
		t.Fatalf("expected 2 profiles and 2 nodes, got %d / %d", len(sum.ByProfile), len(sum.ByNode))
	}
	if sum.ByNode[0].NodeName != "🇯🇵日本东京02-0.1倍" || sum.ByNode[0].Multiplier != 0.1 {
		t.Fatalf("unexpected top node: %+v", sum.ByNode[0])
	}
}

func TestMihomoRunnerAPIClientReusesConnections(t *testing.T) {
	var mu sync.Mutex
	remotes := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remotes[r.RemoteAddr]++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}

	runner := &mihomoRunner{controllerPort: port, secret: "test-secret"}
	defer runner.Stop()

	for i := 0; i < 25; i++ {
		if _, err := runner.apiRequest(context.Background(), http.MethodGet, "/connections", nil); err != nil {
			t.Fatalf("apiRequest #%d failed: %v", i, err)
		}
	}
	mu.Lock()
	distinct := len(remotes)
	mu.Unlock()
	if distinct > 2 {
		t.Fatalf("expected pooled keep-alive connection reuse (<=2 TCP sockets), got %d distinct connections", distinct)
	}
}

func TestBuildMihomoRuntimeConfigDisablesProcessScanAndMarksIdleGroupsLazy(t *testing.T) {
	raw := []byte(`
proxies:
  - name: "JP-01"
    type: vless
    server: jp1.example.com
    port: 443
proxy-groups:
  - name: "自动选择"
    type: url-test
    url: http://cp.cloudflare.com/generate_204
    interval: 300
    proxies:
      - "JP-01"
`)
	out, err := buildMihomoRuntimeConfig(raw, mihomoRuntimeOptions{
		MixedPort:      23456,
		ControllerPort: 23457,
		Secret:         "secret",
		CustomGroups: []ProxyCustomGroup{
			{ID: "cg-1", Name: "自定义故障转移", Type: "fallback", Interval: 60, Nodes: []string{"JP-01"}},
		},
		StrategyMode: "select",
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["find-process-mode"] != "off" {
		t.Fatalf("expected find-process-mode=off, got %v", doc["find-process-mode"])
	}
	groups, _ := doc["proxy-groups"].([]any)
	for _, g := range groups {
		m, _ := g.(map[any]any)
		name := yamlFieldString(m, "name")
		if name == "自定义故障转移" || name == "自动选择" {
			if lazy, _ := m["lazy"].(bool); !lazy {
				t.Fatalf("expected group %q to be lazy=true, got %#v", name, m["lazy"])
			}
		}
	}
}

func TestBuildMihomoRuntimeConfigAppliesUpstreamGroupOverrides(t *testing.T) {
	raw := []byte(`
proxies:
  - name: "JP-01"
    type: vless
    server: jp1.example.com
    port: 443
  - name: "JP-02"
    type: vless
    server: jp2.example.com
    port: 443
proxy-groups:
  - name: "节点选择"
    type: select
    proxies:
      - "JP-01"
      - "JP-02"
  - name: "自动选择"
    type: url-test
    url: http://cp.cloudflare.com/generate_204
    interval: 300
    proxies:
      - "JP-01"
      - "JP-02"
`)
	out, err := buildMihomoRuntimeConfig(raw, mihomoRuntimeOptions{
		MixedPort:      23456,
		ControllerPort: 23457,
		Secret:         "secret",
		GroupOverrides: map[string]ProxyGroupOverride{
			"节点选择": {Type: "fallback", Interval: 45, Icon: "flag:JP"},
			"自动选择": {Type: "select"},
		},
		StrategyMode: "select",
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	groups, _ := doc["proxy-groups"].([]any)
	for _, g := range groups {
		m, _ := g.(map[any]any)
		switch yamlFieldString(m, "name") {
		case "节点选择":
			if yamlFieldString(m, "type") != "fallback" || m["interval"] != 45 {
				t.Fatalf("expected 节点选择 override fallback/45, got %#v", m)
			}
		case "自动选择":
			if yamlFieldString(m, "type") != "select" {
				t.Fatalf("expected 自动选择 override select, got %#v", m)
			}
			if _, hasURL := m["url"]; hasURL {
				t.Fatalf("expected select override to strip url, got %#v", m)
			}
		}
	}
}

func TestProxyServicePerGroupStrategyAndUseGroup(t *testing.T) {
	svc := NewProxyService(t.TempDir(), nil)
	svc.state.ActiveProfileID = "prof-1"
	svc.state.Profiles = []ProxyProfile{{
		ID:            "prof-1",
		Name:          "Test",
		SelectedGroup: "节点选择",
		StrategyMode:  "select",
	}}
	// Set strategy + icon on an upstream group that is NOT the active group.
	if _, err := svc.RPC(context.Background(), "proxySetGroupStrategy", []byte(`{"group":"日本节点","strategyMode":"fallback","failoverInterval":45,"icon":"flag:JP"}`)); err != nil {
		t.Fatal(err)
	}
	prof := svc.state.Profiles[0]
	if prof.SelectedGroup != "节点选择" || prof.StrategyMode != "select" {
		t.Fatalf("editing non-active group must not switch active group: %+v", prof)
	}
	ov := prof.GroupOverrides["日本节点"]
	if ov.Type != "fallback" || ov.Interval != 45 || ov.Icon != "flag:JP" {
		t.Fatalf("unexpected group override: %+v", ov)
	}
	// Explicitly switch active routing to 日本节点 via proxyUseGroup.
	if _, err := svc.RPC(context.Background(), "proxyUseGroup", []byte(`{"group":"日本节点"}`)); err != nil {
		t.Fatal(err)
	}
	prof = svc.state.Profiles[0]
	if prof.SelectedGroup != "日本节点" || prof.StrategyMode != "fallback" || prof.FailoverInterval != 45 {
		t.Fatalf("proxyUseGroup did not activate group with its strategy: %+v", prof)
	}
	// Save a custom group with optional icon and verify active group is preserved.
	if _, err := svc.RPC(context.Background(), "proxySaveCustomGroup", []byte(`{"name":"低倍率组","type":"url-test","interval":120,"icon":"⚡","nodes":["JP-01"]}`)); err != nil {
		t.Fatal(err)
	}
	prof = svc.state.Profiles[0]
	if len(prof.CustomGroups) != 1 || prof.CustomGroups[0].Icon != "⚡" {
		t.Fatalf("custom group icon not saved: %+v", prof.CustomGroups)
	}
	if prof.SelectedGroup != "日本节点" {
		t.Fatalf("creating custom group should preserve active group 日本节点, got %q", prof.SelectedGroup)
	}
	// Test delay config persistence & validation.
	if _, err := svc.RPC(context.Background(), "proxySetDelayConfig", []byte(`{"delayTestUrl":"ftp://invalid"}`)); err == nil {
		t.Fatal("expected invalid delayTestUrl to fail")
	}
	if _, err := svc.RPC(context.Background(), "proxySetDelayConfig", []byte(`{"delayTestUrl":"https://cp.cloudflare.com/generate_204","delayAutoInterval":0}`)); err != nil {
		t.Fatal(err)
	}
	st := svc.Status(context.Background())
	if st.DelayTestURL != "https://cp.cloudflare.com/generate_204" || st.DelayAutoInterval != 0 {
		t.Fatalf("unexpected delay config in status: url=%q interval=%d", st.DelayTestURL, st.DelayAutoInterval)
	}
	svc.Close()
}
