package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go-backend/internal/auth"
	"go-backend/internal/security"
	"go-backend/internal/ws"
)

// Real panel websocket dispatch with two disposable fake agents, not an installation.
func TestRemoteAgentUpdateMixedBatchAndDuplicates(t *testing.T) {
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "false")
	router, h, repo, secret := setupUsersTestRouter(t)
	h.wsServer = ws.NewServer(repo, secret)
	server := httptest.NewServer(h.wsServer)
	defer server.Close()
	var ids []int64
	var counts [2]atomic.Int32
	for i := 0; i < 2; i++ {
		nodeSecret := fmt.Sprintf("batch-agent-test-secret-%d", i)
		now := time.Now().UnixMilli()
		if err := repo.DB().Exec(`INSERT INTO node(name, secret, server_ip, port, created_time, updated_time, status, tcp_listen_addr, udp_listen_addr, inx) VALUES(?, ?, '127.0.0.1', '40000-40010', ?, ?, 0, '[::]', '[::]', 0)`, nodeSecret, nodeSecret, now, now).Error; err != nil {
			t.Fatal(err)
		}
		node, err := repo.GetNodeBySecret(nodeSecret)
		if err != nil || node == nil {
			t.Fatalf("node: %v", err)
		}
		ids = append(ids, node.ID)
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/system-info?type=1&secret="+nodeSecret, nil)
		if err != nil {
			t.Fatal(err)
		}
		crypt, err := security.NewAESCrypto(nodeSecret)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func(index int) {
			defer close(done)
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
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
				var cmd struct {
					Type      string `json:"type"`
					RequestID string `json:"requestId"`
				}
				if json.Unmarshal(plain, &cmd) != nil {
					return
				}
				counts[index].Add(1)
				resp := map[string]interface{}{"type": cmd.Type + "Response", "requestId": cmd.RequestID, "success": index == 0, "message": "accepted; pending"}
				if index == 1 {
					resp["message"] = "localized policy refusal"
					resp["data"] = map[string]string{"reason": remoteAgentUpdateDisabledReason}
				}
				if conn.WriteJSON(resp) != nil {
					return
				}
			}
		}(i)
		defer func() { _ = conn.Close(); <-done }()
		deadline := time.Now().Add(2 * time.Second)
		for !h.wsServer.IsNodeOnline(node.ID) {
			if time.Now().After(deadline) {
				t.Fatal("fake agent did not connect")
			}
			time.Sleep(time.Millisecond)
		}
	}
	token, err := auth.GenerateToken(1, "admin", 0, secret)
	if err != nil {
		t.Fatal(err)
	}
	// Validate the entire batch before dispatch, regardless of where an invalid
	// ID appears. Both valid IDs belong to connected agents in this fixture.
	for _, tc := range []struct {
		name string
		ids  []int64
	}{
		{"zero-first", []int64{0, ids[0], ids[1]}},
		{"zero-last", []int64{ids[0], ids[1], 0}},
		{"negative-first", []int64{-1, ids[0], ids[1]}},
		{"negative-middle", []int64{ids[0], -1, ids[1]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := postJSON(t, router, token, "/api/v1/node/batch-upgrade", map[string]interface{}{"ids": tc.ids, "version": "v1"})
			if out.Code == 0 || out.Msg != "服务器ID无效" {
				t.Fatalf("expected invalid ID rejection: %+v", out)
			}
			// Allow any incorrectly queued websocket writes to reach the agents.
			time.Sleep(100 * time.Millisecond)
			if counts[0].Load() != 0 || counts[1].Load() != 0 {
				t.Fatalf("invalid batch dispatched commands: %d %d", counts[0].Load(), counts[1].Load())
			}
		})
	}

	out := postJSON(t, router, token, "/api/v1/node/batch-upgrade", map[string]interface{}{"ids": ids, "version": "v1"})
	data, ok := out.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data: %+v", out)
	}
	items, ok := data["results"].([]interface{})
	if !ok || len(items) != 2 || out.Code != -2 || data["kind"] != nodeUpgradeBatchResultsKind {
		t.Fatalf("response: %+v", out)
	}
	accepted := items[0].(map[string]interface{})
	rejected := items[1].(map[string]interface{})
	if accepted["success"] != true || rejected["success"] != false || rejected["reason"] != remoteAgentUpdateDisabledReason || rejected["message"] != "localized policy refusal" {
		t.Fatalf("items: %+v", items)
	}
	if counts[0].Load() != 1 || counts[1].Load() != 1 {
		t.Fatalf("dispatch counts %d %d", counts[0].Load(), counts[1].Load())
	}
	for _, duplicate := range [][]int64{{ids[0], ids[0]}, {ids[0], ids[1], ids[0]}} {
		out = postJSON(t, router, token, "/api/v1/node/batch-upgrade", map[string]interface{}{"ids": duplicate, "version": "v1"})
		if out.Code == 0 {
			t.Fatalf("duplicate accepted: %+v", out)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if counts[0].Load() != 1 || counts[1].Load() != 1 {
		t.Fatalf("duplicate dispatched: %d %d", counts[0].Load(), counts[1].Load())
	}
}
