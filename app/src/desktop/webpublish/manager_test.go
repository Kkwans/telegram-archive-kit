package webpublish

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telegramarchivekit/internal/model"
)

func waitStatus(t *testing.T, m *Manager, accept func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		status := m.Status(false)
		if accept(status) {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment never reached expected state: phase=%s message=%s", status.Phase, status.Message)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestRestorePortConflictAndExplicitStop(t *testing.T) {
	library, configDir := t.TempDir(), t.TempDir()
	writeArchive(t, filepath.Join(library, "chats", "local"), "复测聊天", "恢复检查", nil)
	fixtureJSON(t, filepath.Join(library, "library.json"), model.LibraryManifest{Chats: []model.LibraryChat{{Slug: "local", DataScript: "chats/local/data/archive-data.js"}}})
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	discover := func(context.Context) Network {
		return Network{Adapters: []Adapter{{ID: "fixture", IP: "127.0.0.1", LAN: netip.MustParsePrefix("127.0.0.0/8")}}, TailError: "Tailscale 离线"}
	}
	registered := false
	startup := func(enabled bool) error { registered = enabled; return nil }
	current := func() string { return library }
	m := NewManager(configDir, current, discover, startup)
	defer m.Close()
	config := Config{Scope: Scope{All: true}, Adapter: "fixture", Tailscale: true, Port: port, Auto: true}
	if err := m.Save(config, true); err != nil || !registered {
		t.Fatalf("could not start and register recovery: %v", err)
	}
	waiting := waitStatus(t, m, func(s Status) bool { return s.Phase == "waiting" && len(s.Endpoints) == 2 })
	if waiting.PortLocked || !waiting.Endpoints[1].PortBlocked {
		t.Fatalf("occupied port should be identified and editable: %+v", waiting.Endpoints)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config.Port = free.Addr().(*net.TCPAddr).Port
	free.Close()
	if err := m.Save(config, false); err != nil {
		t.Fatalf("changing a port while no listeners are active: %v", err)
	}
	busy.Close()
	running := waitStatus(t, m, func(s Status) bool { return s.Phase == "running" })
	if !running.PortLocked || running.Config.Port != config.Port {
		t.Fatal("listener should use the new port and lock it")
	}
	other := config
	other.Port = port
	if err := m.Save(other, false); err == nil {
		t.Fatal("changing a live port must require stopping the deployment")
	}
	var address string
	for _, endpoint := range running.Endpoints {
		if endpoint.Kind == "lan" {
			address = endpoint.URL
		}
	}
	if address == "" || running.Published != 1 {
		t.Fatal("LAN should remain usable when Tailscale is unavailable")
	}
	if err := m.SwitchLibrary(func() error { t.Fatal("library switch called while deploying"); return nil }); err == nil {
		t.Fatal("library switch should require stop")
	}
	client := &http.Client{Timeout: time.Second}
	res, err := client.Get(address + "library-data.js")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(b), "local") {
		t.Fatal("no published manifest over the listener")
	}
	if !m.HasAddress(address) || !m.HasAddress(address+"index.html") || m.HasAddress(address+"reader.html") {
		t.Fatal("classic-only deployment should allow root and index.html")
	}
	config.Themes = []string{"reader", "gallery", "reader"}
	if err := m.Save(config, false); err != nil {
		t.Fatal(err)
	}
	config.Themes[0] = "classic"
	status := m.Status(false)
	if strings.Join(status.Config.Themes, ",") != "reader,gallery" || !status.PortLocked || !m.HasAddress(address) {
		t.Fatalf("live theme update changed listener or order: %+v", status)
	}
	status.Config.Themes[0] = "classic"
	for _, invalid := range [][]string{{}, {"unknown"}, {"reader", "../index.html"}} {
		config.Themes = invalid
		if err := m.Save(config, false); err == nil {
			t.Fatalf("accepted invalid themes: %v", invalid)
		}
	}
	if !m.HasAddress(address) || !m.HasAddress(address+"reader.html") || !m.HasAddress(address+"gallery.html") {
		t.Fatal("running deployment lost an enabled theme after invalid settings or snapshot mutation")
	}
	for _, suffix := range []string{"index.html", "reader.html#hash", "gallery.html?a=b", "assets/reader.js", "../gallery.html"} {
		if m.HasAddress(address + suffix) {
			t.Fatalf("accepted an inactive or non-canonical address: %s", suffix)
		}
	}
	res, err = client.Get(address + "assets/themes.js")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(b), `["reader","gallery"]`) {
		t.Fatalf("live listener did not update its enabled themes: %s", b)
	}
	m.Close()
	if m.HasAddress(address) || m.HasAddress(address+"reader.html") {
		t.Fatal("closed deployment kept a stale launch URL")
	}
	if res, err := client.Get(address); err == nil {
		res.Body.Close()
		t.Fatal("closing the app must close the listener")
	}
	restored := NewManager(configDir, current, discover, startup)
	defer restored.Close()
	restored.Restore()
	running = waitStatus(t, restored, func(s Status) bool { return s.Phase == "running" })
	if strings.Join(running.Config.Themes, ",") != "reader,gallery" || restored.HasAddress(address+"index.html") || !restored.HasAddress(address+"gallery.html") {
		t.Fatal("saved theme selection was lost on restart")
	}
	if err := restored.Stop(); err != nil {
		t.Fatal(err)
	}
	if restored.HasAddress(address) || restored.HasAddress(address+"gallery.html") {
		t.Fatal("stopped deployment kept a stale launch URL")
	}
	restored.Close()
	stopped := NewManager(configDir, current, discover, startup)
	defer stopped.Close()
	stopped.Restore()
	if stopped.Requested() {
		t.Fatal("an explicitly stopped deployment must not resume")
	}
}

func TestLANDefaultsAndSavedPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web-publication.json")
	fresh := readConfig(path)
	if fresh.Adapter != autoLAN || !fresh.LANIPv6 || fresh.Resume {
		t.Fatalf("expected automatic dual-stack LAN when starting a fresh deployment: %+v", fresh)
	}
	if err := os.WriteFile(path, []byte(`{"port":8780,"adapter":"","tailscale":true,"resume":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	legacy := readConfig(path)
	if legacy.Adapter != "" || legacy.LANIPv6 || !legacy.Tailscale || !legacy.Resume {
		t.Fatalf("saved access settings must not expand on upgrade: %+v", legacy)
	}
}

func TestLANBindings(t *testing.T) {
	adapters := []Adapter{
		{ID: "ONE", IP: "192.168.20.5", LAN: netip.MustParsePrefix("192.168.20.0/24"), IPv6: "fd00:20::5", LAN6: netip.MustParsePrefix("fd00:20::/64")},
		{ID: "TWO", IP: "10.0.0.5", LAN: netip.MustParsePrefix("10.0.0.0/24")},
	}
	all := lanBindings(adapters, autoLAN, true, 8780)
	if len(all) != 3 || !all[1].ip.Is6() || all[1].port != 8780 || all[1].from.Contains(netip.MustParseAddr("fd00:21::5")) {
		t.Fatalf("expected on-link IPv4 and IPv6 bindings: %+v", all)
	}
	if got := lanBindings(adapters, "{one}", false, 8780); len(got) != 1 || !got[0].ip.Is4() {
		t.Fatalf("legacy adapter ID with IPv6 disabled: %+v", got)
	}
}
