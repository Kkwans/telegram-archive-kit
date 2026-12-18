//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telegramarchivekit/desktop/webpublish"
	takapp "telegramarchivekit/internal/app"
)

// Model a fresh desktop session after Windows has already mounted the
// selected SSH share, with a pending deployment from the prior session.
func coldMountedLibrary(t *testing.T, pending bool) (*Bridge, savedRemoteConnection) {
	t.Helper()
	root, config := t.TempDir(), t.TempDir()
	t.Setenv("TAK_CONFIG_DIR", config)
	t.Setenv("TAK_LIBRARY_ROOT", root)
	facade, err := takapp.OpenFacade()
	if err != nil {
		t.Fatal(err)
	}
	if err = facade.AcquireLibraryLock(); err != nil {
		t.Fatal(err)
	}
	id, err := facade.RegisterCurrentLibrary()
	if err != nil {
		t.Fatal(err)
	}
	if err = facade.SetCurrentLibraryIdentity(root, id); err != nil {
		t.Fatal(err)
	}
	facade.ReleaseLibraryLock()
	t.Cleanup(facade.ReleaseLibraryLock)
	if !facade.ManagedRemoteUnavailable() {
		t.Fatal("expected an unopened saved library")
	}
	endpoint := remoteEndpoint{Kind: "ssh", Name: "fixture-nas", Path: "/archive"}
	c := savedRemoteConnection{ID: id, Root: root, remoteEndpoint: endpoint, AutoReconnect: true, MountOnLogin: true}
	drive := strings.ToUpper(filepath.VolumeName(root)[:1])
	b := &Bridge{facade: facade, mounts: map[string]*rcloneMount{drive: {endpoint: endpoint, libraryRoot: root, ready: true}}}
	s := newRemoteConnections(b)
	b.remoteConnections = s
	t.Cleanup(s.close)
	s.records = []savedRemoteConnection{c}
	if pending {
		data, err := json.Marshal(map[string]any{"resume": true, "port": 8780, "library": root, "scope": map[string]any{"all": false}})
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string][]byte{"web-publication.json": data, ".web-publication-worker": []byte("fixture")} {
			if err = os.WriteFile(filepath.Join(config, k), v, 0600); err != nil {
				t.Fatal(err)
			}
		}
		b.publication = webpublish.NewController(config, facade.PublicationRoot)
		t.Cleanup(b.publication.Close)
		if !b.publication.Requested() {
			t.Fatal("pending publication not detected")
		}
	}
	return b, c
}

func TestRemoteRecoveryColdStartWithPendingPublication(t *testing.T) {
	b, c := coldMountedLibrary(t, true)
	s := b.remoteConnections
	var last time.Time
	var generation uint64
	s.poll(&last, &generation)
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("reconnect hung")
	}
	result, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	item := result.Connections[0]
	if item.Status != "connected" || b.facade.ActivePlanLibraryID() != c.ID || b.facade.PublicationRoot() != c.Root {
		t.Fatalf("mounted=%t status=%s reason=%s available=%t", item.Mounted, item.Status, item.Message, !b.facade.ManagedRemoteUnavailable())
	}
	if !b.publication.Requested() {
		t.Fatal("same-library recovery stopped the deployment")
	}
	if _, err = b.facade.LibraryChats(); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteRecoveryManualRetryColdStart(t *testing.T) {
	b, c := coldMountedLibrary(t, true)
	b.remoteConnections.recordFailureLocked(c, context.DeadlineExceeded)
	result, err := b.dispatch(context.Background(), "remoteStatus", json.RawMessage(`{"retry":true}`))
	if err != nil {
		t.Fatal(err)
	}
	status := result.(takapp.RemoteStatusDTO)
	if !status.Reachable || b.facade.ActivePlanLibraryID() != c.ID {
		t.Fatalf("manual retry failed: %s", status.Error)
	}
}

func TestRemoteRecoveryStatusAndIdentity(t *testing.T) {
	b, c := coldMountedLibrary(t, true)
	s := b.remoteConnections
	ctx := context.Background()
	s.recordFailureLocked(c, context.DeadlineExceeded)
	status, err := s.libraryStatus(ctx, false, "")
	if err != nil || status.Reachable || !strings.Contains(status.Error, "网络") || s.flight != nil {
		t.Fatalf("passive probe must show the reason without reconnecting: %+v, %v", status, err)
	}
	if _, err := s.libraryStatus(ctx, true, "stale-key"); err == nil {
		t.Fatal("a stale retry was accepted")
	}
	if err := os.WriteFile(filepath.Join(c.Root, ".runtime", "library-id"), []byte(strings.Repeat("0", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.libraryStatus(ctx, true, b.facade.LibraryKey()); err == nil || classifyRemoteError(err).status != "identity_mismatch" {
		t.Fatalf("different identity was not rejected: %v", err)
	}
	if !b.facade.ManagedRemoteUnavailable() || b.facade.PublicationRoot() != "" {
		t.Fatal("mismatched library was opened")
	}
	if _, err := os.Stat(filepath.Join(c.Root, ".runtime", "session.json")); !os.IsNotExist(err) {
		t.Fatal("a session was written to an unverified library")
	}
}

func TestRemoteRecoveryPendingDeploymentStillBlocksSwitch(t *testing.T) {
	b, c := coldMountedLibrary(t, true)
	called := false
	change := func() error { called = true; return nil }
	if err := b.publication.SwitchLibrary(change); err == nil || called {
		t.Fatal("switch was allowed while deployment was pending")
	}
	if err := b.publication.RestoreCurrentLibrary(t.TempDir(), change); err == nil || called {
		t.Fatal("a different path was allowed")
	}
	if err := b.publication.RestoreCurrentLibrary(c.Root, change); err != nil || !called {
		t.Fatalf("same path was blocked: %v", err)
	}
}

func TestRemoteRecoveryRetryJoinsExistingAttempt(t *testing.T) {
	b, c := coldMountedLibrary(t, false)
	s := b.remoteConnections
	f := &remoteFlight{id: c.ID, done: make(chan struct{})}
	s.flight = f
	got, err := s.retryCurrent(c.Root, c.ID)
	if got != f || err != nil {
		t.Fatalf("retry did not join existing attempt: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.libraryStatus(ctx, true, b.facade.LibraryKey()); err != context.Canceled {
		t.Fatalf("wait ignored cancellation: %v", err)
	}
	if s.flight != f {
		t.Fatal("a cancelled waiter replaced the shared connection")
	}
	close(f.done)
	s.flight = nil
}

func TestRemoteRecoveryDoesNotReplaceSavedEndpointWithAnotherMount(t *testing.T) {
	b, c := coldMountedLibrary(t, true)
	s := b.remoteConnections
	mount := b.remoteMountAt(c.Root)
	mount.endpoint.Name = "other-host"
	saved, exists := s.currentConnectionLocked()
	if !exists || !saved.remoteEndpoint.same(c.remoteEndpoint) {
		t.Fatal("another mount on a reused drive overrode the saved endpoint")
	}
	if err := s.validateExplicitProbe(context.Background(), c.Root, false); err == nil {
		t.Fatal("a reused drive must not be trusted")
	}
}

func TestRemoteRecoveryOrdinaryColdStartWithoutWebPublication(t *testing.T) {
	b, c := coldMountedLibrary(t, false)
	s := b.remoteConnections
	if _, err := s.libraryStatus(context.Background(), true, b.facade.LibraryKey()); err != nil {
		t.Fatal(err)
	}
	if b.facade.ActivePlanLibraryID() != c.ID {
		t.Fatal("no active session")
	}
	b.facade.SuspendRemoteLibrary(c.Root, c.ID)
	s.refreshSelection()
	if status, err := s.libraryStatus(context.Background(), false, ""); err != nil || !status.Reachable {
		t.Fatalf("existing session failed to resume: %+v, %v", status, err)
	}
	var last time.Time
	var generation uint64
	s.poll(&last, &generation)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current.ready || s.flight != nil {
		t.Fatal("resumed session started a redundant reconnect")
	}
}
