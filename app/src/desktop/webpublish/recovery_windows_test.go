package webpublish

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Microsoft/go-winio"
)

func TestOldConfigDefaultsToStoppingOnExit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "web-publication.json")
	fixtureFile(t, file, []byte(`{"port":8780,"auto":true,"resume":true}`))
	config := readConfig(file)
	if !config.Auto || !config.Resume || config.KeepOnExit || config.RestartOnFailure || config.RestartLimit != 3 || config.Scope.All {
		t.Fatalf("unexpected migration defaults: %+v", config)
	}
}

func TestDefaultScopeDoesNotReplaceSavedChatSelection(t *testing.T) {
	file := filepath.Join(t.TempDir(), "web-publication.json")
	if cfg := readConfig(file); !cfg.Scope.All || cfg.Resume {
		t.Fatalf("new deployments should select the entire library and stay stopped: %+v", cfg)
	}
	fixtureFile(t, file, []byte(`{"port":8780,"library":"original-library","scope":{"all":false,"chats":[{"slug":"existing-chat","id":"42"}]}}`))
	if cfg := readConfig(file); cfg.Scope.All || len(cfg.Scope.Chats) != 1 || cfg.Scope.Chats[0].Slug != "existing-chat" {
		t.Fatalf("saved chat selection was replaced: %+v", cfg.Scope)
	}
	m := NewManager(filepath.Dir(file), func() string { return "another-library" }, nil, nil)
	defer m.Close()
	if status := m.Status(false); !status.Config.Scope.All || status.Requested {
		t.Fatalf("a different library should use the default scope without starting: %+v", status)
	}
}

func TestNewLaunchRevokesPreviousRecovery(t *testing.T) {
	dir := t.TempDir()
	first, err := startWorkerRun(dir)
	if err != nil || !workerRequested(dir, first) {
		t.Fatalf("first run failed: %v", err)
	}
	if err := stopWorkerRun(dir); err != nil || workerRequested(dir, first) {
		t.Fatalf("stopped worker remained authorized: %v", err)
	}
	second, err := startWorkerRun(dir)
	if err != nil || !workerRequested(dir, second) || workerRequested(dir, first) {
		t.Fatalf("new run did not replace the previous run: %v", err)
	}
}

func TestControllerRejectsThemeChangesOnLegacyWorker(t *testing.T) {
	dir, library := t.TempDir(), t.TempDir()
	sid, err := processSID()
	if err != nil {
		t.Fatal(err)
	}
	pipe, err := winio.ListenPipe(pipeName(dir), &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")"})
	if err != nil {
		t.Fatal(err)
	}
	const address = "http://[fd7a:115c:a1e0::1]:8780/"
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req controlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		reply := controlReply{Status: Status{Requested: true, Endpoints: []Endpoint{{URL: address}}}}
		switch req.Action {
		case "status":
		case "save":
			t.Error("legacy worker would silently accept a change it cannot apply")
		default:
			reply.Error = "不支持的后台部署操作"
		}
		_ = json.NewEncoder(w).Encode(reply)
	})}
	defer server.Close()
	go server.Serve(pipe)
	c := NewController(dir, func() string { return library })
	defer c.Close()
	if !c.HasAddress(address) || !c.HasAddress(address+"index.html") || c.HasAddress(address+"reader.html") {
		t.Fatal("the previous release only supports classic addresses")
	}
	if err := c.Save(Config{Themes: []string{"reader"}}, false); err == nil || !strings.Contains(err.Error(), "旧版") {
		t.Fatalf("expected a stop-and-restart message, got %v", err)
	}
}

func TestRunningWorkerAllowsOnlySameLibraryRecovery(t *testing.T) {
	dir, library, other := t.TempDir(), t.TempDir(), t.TempDir()
	sid, err := processSID()
	if err != nil {
		t.Fatal(err)
	}
	pipe, err := winio.ListenPipe(pipeName(dir), &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")"})
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req controlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action != "status" {
			t.Errorf("unexpected deployment command during reconnect: %s", req.Action)
		}
		_ = json.NewEncoder(w).Encode(controlReply{Status: Status{Requested: true, Library: library, Phase: "running"}})
	})}
	defer server.Close()
	go server.Serve(pipe)
	c := NewController(dir, func() string { return "" })
	defer c.Close()
	calls := 0
	change := func() error { calls++; return nil }
	if err := c.RestoreCurrentLibrary(library, change); err != nil || calls != 1 {
		t.Fatalf("reopen blocked: %v", err)
	}
	if err := c.RestoreCurrentLibrary(other, change); err == nil || calls != 1 {
		t.Fatal("reopen was allowed for a different library")
	}
	if err := c.SwitchLibrary(change); err == nil || calls != 1 {
		t.Fatal("ordinary switch was allowed")
	}
}
