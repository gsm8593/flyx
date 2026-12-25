package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"go-backend/internal/http/response"
	"go-backend/internal/store/model"
	"go-backend/internal/ws"
)

func TestNodeDeleteRemoteUninstallDenied(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "batch"}[batch], func(t *testing.T) {
			a := newCleanupAgentWithReply(t, func(c cleanupAgentCommand) ws.CommandResult {
				if c.Type == "UninstallAgent" {
					return ws.CommandResult{Success: false, Message: "remote uninstall disabled", Data: map[string]interface{}{"reason": "remote_agent_uninstall_disabled"}}
				}
				return ws.CommandResult{Success: true}
			})
			if batch {
				if err := a.h.repo.DB().Create(&model.Node{ID: 2, Name: "offline", Secret: "other-secret", ServerIP: "198.51.100.2", Port: "30000"}).Error; err != nil {
					t.Fatal(err)
				}
				var result nodeBatchDeleteResult
				decodeNodeDelete(t, postJSONToHandler(t, a.h.nodeBatchDelete, map[string]interface{}{"ids": []int{1, 2}, "uninstall": true}), &result)
				if result.Deleted != 0 || result.Failed != 2 || result.Pending != 0 || len(result.Warnings) != 2 || !strings.Contains(result.Warnings[0], "未删除") {
					t.Fatalf("batch: %+v", result)
				}
				if node, err := a.h.repo.GetNodeByID(2); err != nil || node == nil {
					t.Fatalf("offline node lost: %+v %v", node, err)
				}
			} else {
				rec := postJSONToHandler(t, a.h.nodeDelete, map[string]interface{}{"id": 1, "uninstall": true})
				var result response.R
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.Code == 0 || !strings.Contains(result.Msg, "未删除") {
					t.Fatalf("single: %+v", result)
				}
			}
			n, err := a.h.repo.GetNodeByID(1)
			if err != nil || n == nil {
				t.Fatalf("node lost: %+v %v", n, err)
			}
			pending, err := a.h.repo.GetNodeUninstallBySecret("cleanup-regression-node")
			if err != nil || pending != nil {
				t.Fatalf("unexpected pending: %+v %v", pending, err)
			}
			if len(a.commandsOfType("UninstallAgent")) != 0 {
				t.Fatal("unexpected remote uninstall command")
			}
		})
	}
}
