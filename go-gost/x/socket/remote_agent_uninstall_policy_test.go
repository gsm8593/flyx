package socket

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRemoteUninstallPolicyAndWebSocket(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"device.id": "device-sentinel", "traffic-spool/pending.json": "traffic-sentinel", "config.json": "config-sentinel"}
	for name, value := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	oldDir, oldTune, oldKernel, oldExit, oldStart := uninstallDataDir, uninstallRestoreTuning, uninstallKernels, uninstallExit, uninstallStartScript
	uninstallDataDir = func() string { return dir }
	called := make(chan string, 8)
	uninstallRestoreTuning = func() error { called <- "tuning"; return nil }
	uninstallKernels = func() error { called <- "kernel"; return nil }
	uninstallExit = func(int) { called <- "exit" }
	uninstallStartScript = func(string) error { called <- "script"; return nil }
	uninstallStarted.Store(false)
	t.Cleanup(func() {
		uninstallDataDir, uninstallRestoreTuning, uninstallKernels, uninstallExit, uninstallStartScript = oldDir, oldTune, oldKernel, oldExit, oldStart
		uninstallStarted.Store(false)
	})
	key := "FLYX_ALLOW_REMOTE_AGENT_UNINSTALL"
	old, wasSet := os.LookupEnv(key)
	t.Cleanup(func() {
		if wasSet {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
	r := NewWebSocketReporter("", "")
	defer r.Stop()
	for _, v := range []string{"", "0", "false", "true", " 1", "1 ", "invalid"} {
		t.Setenv(key, v)
		if err := r.handleUninstallAgent(); !errors.Is(err, errRemoteAgentUninstallDisabled) {
			t.Fatalf("value %q: %v", v, err)
		}
	}
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	if err := r.handleUninstallAgent(); !errors.Is(err, errRemoteAgentUninstallDisabled) {
		t.Fatal(err)
	}
	upgrader := websocket.Upgrader{}
	ready := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c, err := upgrader.Upgrade(w, req, nil)
		if err == nil {
			ready <- c
		}
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn := <-ready
	r.conn, r.connected, r.aesCrypto = conn, true, nil
	go r.receiveMessages()
	if err := client.WriteJSON(CommandMessage{Type: "UninstallAgent", RequestId: "uninstall-test"}); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, b, err := client.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var response CommandResponse
	if err := json.Unmarshal(b, &response); err != nil {
		t.Fatal(err)
	}
	data, ok := response.Data.(map[string]interface{})
	if response.Success || response.Type != "UninstallAgentResponse" || response.RequestId != "uninstall-test" || !strings.Contains(response.Message, key) || !ok || data["reason"] != remoteAgentUninstallDisabledReason {
		t.Fatalf("response: %+v", response)
	}
	// Wait longer than the async uninstall delay to catch accidental scheduling.
	time.Sleep(1200 * time.Millisecond)
	select {
	case step := <-called:
		t.Fatalf("unexpected uninstall step %s", step)
	default:
	}
	if uninstallStarted.Load() || AgentUninstalled() {
		t.Fatal("uninstall state changed")
	}
	for name, want := range files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	// The same live socket still accepts another denied request.
	if err := client.WriteJSON(CommandMessage{Type: "UninstallAgent", RequestId: "again"}); err != nil {
		t.Fatal(err)
	}
	_, b, err = client.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &response); err != nil || response.Success || response.RequestId != "again" {
		t.Fatalf("second response %s: %v", b, err)
	}
}

func TestRemoteUninstallExactOptIn(t *testing.T) {
	t.Setenv("FLYX_ALLOW_REMOTE_AGENT_UNINSTALL", "1")
	oldTune, oldKernels, oldPath, oldDir, oldContainer, oldStart := uninstallRestoreTuning, uninstallKernels, uninstallBinaryPath, uninstallDataDir, uninstallInContainer, uninstallStartScript
	defer func() {
		uninstallRestoreTuning, uninstallKernels, uninstallBinaryPath, uninstallDataDir, uninstallInContainer, uninstallStartScript = oldTune, oldKernels, oldPath, oldDir, oldContainer, oldStart
		uninstallStarted.Store(false)
	}()
	dir := filepath.Join(t.TempDir(), "flyx-agent")
	uninstallRestoreTuning = func() error { return nil }
	uninstallKernels = func() error { return nil }
	uninstallBinaryPath = func() string { return filepath.Join(dir, "flyx-agent") }
	uninstallDataDir = func() string { return dir }
	uninstallInContainer = func() bool { return false }
	started := make(chan string, 1)
	uninstallStartScript = func(script string) error { started <- script; return nil }
	uninstallStarted.Store(false)
	if err := (&WebSocketReporter{}).handleUninstallAgent(); err != nil {
		t.Fatalf("explicit opt-in rejected: %v", err)
	}
	select {
	case script := <-started:
		if !strings.Contains(script, "rm -rf") || !strings.Contains(script, dir) {
			t.Fatalf("not the expected destructive script: %s", script)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opt-in did not reach fake script launcher")
	}
}
