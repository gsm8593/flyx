package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go-backend/internal/auth"
	"go-backend/internal/security"
	"go-backend/internal/ws"

	"github.com/gorilla/websocket"
)

// Exercises the actual panel websocket transport against a disposable fake
// agent. No agent binary is downloaded, installed or restarted.
func TestRemoteAgentUpdatePanelDispatchIntegration(t *testing.T) {
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "false")
	router, h, repo, secret := setupUsersTestRouter(t)
	const nodeSecret = "policy-integration-node-secret"
	now := time.Now().UnixMilli()
	if err := repo.DB().Exec(`INSERT INTO node(name, secret, server_ip, port, created_time, updated_time, status, tcp_listen_addr, udp_listen_addr, inx) VALUES('policy-node', ?, '127.0.0.1', '40000-40010', ?, ?, 0, '[::]', '[::]', 0)`, nodeSecret, now, now).Error; err != nil {
		t.Fatal(err)
	}
	node, err := repo.GetNodeBySecret(nodeSecret)
	if err != nil || node == nil {
		t.Fatalf("get node: %v", err)
	}
	// Avoid background redeployment; it is unrelated to this test.
	h.wsServer = ws.NewServer(repo, secret)
	server := httptest.NewServer(h.wsServer)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/system-info?type=1&secret="+nodeSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	crypt, err := security.NewAESCrypto(nodeSecret)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	allow := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var wrapper struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(raw, &wrapper) != nil {
				return
			}
			plain, err := crypt.Decrypt(wrapper.Data)
			if err != nil {
				return
			}
			var payload struct {
				Type      string `json:"type"`
				RequestID string `json:"requestId"`
			}
			if json.Unmarshal(plain, &payload) != nil {
				return
			}
			if payload.Type == "UpgradeAgent" {
				const base = "https://github.com/gsm8593/flyx/releases/download/v1/gost-{ARCH}"
				if !strings.Contains(string(plain), base+`"`) || !strings.Contains(string(plain), base+`.sha256"`) {
					t.Error("unexpected agent binary or checksum source")
				}
			}
			mu.Lock()
			seen = append(seen, payload.Type)
			success := allow
			mu.Unlock()
			message := "远程 Agent 升级和回退已被 FLYX_DISABLE_REMOTE_AGENT_UPDATES 禁用"
			if success {
				message = "test accepted; not an installation"
			}
			response := map[string]interface{}{"type": payload.Type + "Response", "requestId": payload.RequestID, "success": success, "message": message}
			if err := conn.WriteJSON(response); err != nil {
				return
			}
		}
	}()
	defer func() { _ = conn.Close(); <-done }()
	deadline := time.Now().Add(2 * time.Second)
	for !h.wsServer.IsNodeOnline(node.ID) {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	token, err := auth.GenerateToken(1, "admin", 0, secret)
	if err != nil {
		t.Fatal(err)
	}
	paths := []struct {
		path    string
		body    interface{}
		command string
		count   int
	}{
		{"/api/v1/node/upgrade", map[string]interface{}{"id": node.ID, "version": "v1"}, "UpgradeAgent", 1},
		{"/api/v1/node/rollback", map[string]interface{}{"id": node.ID}, "RollbackAgent", 1},
		{"/api/v1/node/batch-upgrade", map[string]interface{}{"ids": []int64{node.ID, 99999}, "version": "v1"}, "UpgradeAgent", 1},
	}
	for _, tc := range paths {
		out := postJSON(t, router, token, tc.path, tc.body)
		if out.Code == 0 {
			t.Fatalf("%s reported success after agent rejection: %+v", tc.path, out)
		}
		if strings.HasSuffix(tc.path, "batch-upgrade") {
			data := out.Data.(map[string]interface{})
			results := data["results"].([]interface{})
			if len(results) != 2 {
				t.Fatalf("batch result count: %+v", data)
			}
			item := results[0].(map[string]interface{})
			if item["success"] != false || item["reason"] != remoteAgentUpdateDisabledReason || !strings.Contains(item["message"].(string), "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
				t.Fatalf("batch rejection: %+v", item)
			}
			if results[1].(map[string]interface{})["success"] != false {
				t.Fatalf("offline node falsely accepted: %+v", results[1])
			}
		} else if !strings.Contains(out.Msg, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
			t.Fatalf("missing agent error: %+v", out)
		}
		mu.Lock()
		got := append([]string(nil), seen...)
		seen = nil
		mu.Unlock()
		if len(got) != tc.count {
			t.Fatalf("%s dispatch count: %v", tc.path, got)
		}
		for _, cmd := range got {
			if cmd != tc.command {
				t.Fatalf("unexpected dispatch %v", got)
			}
		}
	}
	mu.Lock()
	allow = true
	mu.Unlock()
	for _, tc := range paths {
		out := postJSON(t, router, token, tc.path, tc.body)
		if (strings.HasSuffix(tc.path, "batch-upgrade") && out.Code == 0) || (!strings.HasSuffix(tc.path, "batch-upgrade") && out.Code != 0) {
			t.Fatalf("allowed dispatch %s: %+v", tc.path, out)
		}
		mu.Lock()
		got := append([]string(nil), seen...)
		seen = nil
		mu.Unlock()
		if len(got) != tc.count {
			t.Fatalf("allowed dispatch %s count: %v", tc.path, got)
		}
	}
	// Disabling panel itself must reject without writing to the websocket.
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "1")
	for _, tc := range paths {
		out := postJSON(t, router, token, tc.path, tc.body)
		if out.Code == 0 || !strings.Contains(out.Msg, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
			t.Fatalf("panel refusal: %+v", out)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 0 {
		t.Fatalf("panel dispatched while disabled: %v", seen)
	}
}
