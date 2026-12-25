package socket

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRemoteAgentUpdatePolicyValues(t *testing.T) {
	const key = "FLYX_DISABLE_REMOTE_AGENT_UPDATES"
	old, set := os.LookupEnv(key)
	t.Cleanup(func() {
		if set {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
	for _, tc := range []struct {
		value           string
		unset, disabled bool
	}{
		{"", true, false}, {"0", false, false}, {" FaLsE ", false, false},
		{"1", false, true}, {"true", false, true}, {"", false, true}, {"flase", false, true},
	} {
		if tc.unset {
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Setenv(key, tc.value)
		}
		if got := remoteAgentUpdatesDisabled(); got != tc.disabled {
			t.Fatalf("%q unset=%v: disabled %v", tc.value, tc.unset, got)
		}
	}
}

func TestRemoteAgentUpdateCommandResponses(t *testing.T) {
	var hits atomic.Int32
	artifact := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); http.Error(w, "unexpected", 500) }))
	defer artifact.Close()
	upgrader := websocket.Upgrader{}
	serverConn := make(chan *websocket.Conn, 1)
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConn <- conn
	}))
	defer wsServer.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn := <-serverConn
	defer conn.Close()
	reporter := NewWebSocketReporter("", "")
	defer reporter.Stop()
	reporter.conn = conn
	reporter.connected = true
	// Avoid encryption for this local websocket fixture.
	reporter.aesCrypto = nil
	send := func(command string, data interface{}) CommandResponse {
		t.Helper()
		request := CommandMessage{Type: command, Data: data, RequestId: command + "-id"}
		reporter.routeCommand(reporter.ctx, request)
		if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		_, payload, err := client.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var response CommandResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatal(err)
		}
		if response.Type != command+"Response" || response.RequestId != request.RequestId {
			t.Fatalf("response correlation: %+v", response)
		}
		return response
	}
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "1")
	for _, command := range []string{"UpgradeAgent", "RollbackAgent"} {
		for i := 0; i < 2; i++ {
			response := send(command, map[string]string{"downloadUrl": artifact.URL + "/custom-source", "checksumUrl": artifact.URL + "/sum"})
			if response.Success || !strings.Contains(response.Message, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
				t.Fatalf("%s: %+v", command, response)
			}
			data, ok := response.Data.(map[string]interface{})
			if !ok || data["reason"] != remoteAgentUpdateDisabledReason {
				t.Fatalf("missing policy reason: %+v", response)
			}
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("disabled upgrade contacted source %d times", hits.Load())
	}
	// Unrelated command proceeds to its ordinary validation, not policy denial.
	response := send("TcpPing", nil)
	if strings.Contains(response.Message, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
		t.Fatalf("unrelated command blocked: %+v", response)
	}
	// Explicit opt-in to legacy behavior reaches ordinary input validation;
	// no binary is touched and no restart is scheduled.
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "false")
	response = send("UpgradeAgent", nil)
	if response.Success || strings.Contains(response.Message, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
		t.Fatalf("allowed command did not reach validation: %+v", response)
	}
}
