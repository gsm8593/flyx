package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go-backend/internal/http/response"
	"go-backend/internal/store/model"
	"go-backend/internal/store/repo"
	"go-backend/internal/ws"
)

func decodeNodeDelete(t *testing.T, rec *httptest.ResponseRecorder, into interface{}) {
	t.Helper()
	var out response.R
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != 0 {
		t.Fatalf("delete failed: %+v", out)
	}
	raw, err := json.Marshal(out.Data)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func assertNodeGone(t *testing.T, r *repo.Repository, id int64) {
	t.Helper()
	if node, err := r.GetNodeByID(id); err != nil || node != nil {
		t.Fatalf("node %d remains: %+v %v", id, node, err)
	}
}

func newOfflineNodeHandler(t *testing.T) *Handler {
	t.Helper()
	r, err := repo.Open(filepath.Join(t.TempDir(), "offline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for _, n := range []model.Node{
		{ID: 1, Name: "tokyo", Secret: "offline-secret-1", ServerIP: "198.51.100.1", Port: "30000"},
		{ID: 2, Name: "osaka", Secret: "offline-secret-2", ServerIP: "198.51.100.2", Port: "30000"},
	} {
		if err := r.DB().Create(&n).Error; err != nil {
			t.Fatal(err)
		}
	}
	return &Handler{repo: r, wsServer: ws.NewServer(r, "test-jwt-secret")}
}

func TestNodeDeleteOfflineUninstallBlocked(t *testing.T) {
	h := newOfflineNodeHandler(t)
	var out response.R
	rec := postJSONToHandler(t, h.nodeDelete, map[string]interface{}{"id": 1, "uninstall": true})
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code == 0 || !strings.Contains(out.Msg, "未删除") {
		t.Fatalf("uninstall was not refused: %+v", out)
	}
	if n, err := h.repo.GetNodeByID(1); err != nil || n == nil {
		t.Fatalf("node lost: %+v %v", n, err)
	}
	if pending, err := h.repo.GetNodeUninstallBySecret("offline-secret-1"); err != nil || pending != nil {
		t.Fatalf("unexpected pending: %+v %v", pending, err)
	}
	var got nodeDeleteResult
	decodeNodeDelete(t, postJSONToHandler(t, h.nodeDelete, map[string]interface{}{"id": 2}), &got)
	assertNodeGone(t, h.repo, 2)
}

func TestNodeBatchDeleteUninstallBlocked(t *testing.T) {
	h := newOfflineNodeHandler(t)
	var got nodeBatchDeleteResult
	decodeNodeDelete(t, postJSONToHandler(t, h.nodeBatchDelete, map[string]interface{}{"ids": []interface{}{1, "2"}, "uninstall": true}), &got)
	if got.Deleted != 0 || got.Failed != 2 || got.Pending != 0 || got.Uninstalled != 0 {
		t.Fatalf("summary %+v", got)
	}
	for _, id := range []int64{1, 2} {
		if n, err := h.repo.GetNodeByID(id); err != nil || n == nil {
			t.Fatalf("node %d lost: %+v %v", id, n, err)
		}
	}
}

func TestDeletedAgentPendingNeverDispatched(t *testing.T) {
	r, err := repo.Open(filepath.Join(t.TempDir(), "reconnect.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	const secret = "deleted-node-secret"
	if err := r.AddNodeUninstall(secret, "tokyo", time.Now()); err != nil {
		t.Fatal(err)
	}
	server := ws.NewServer(r, "test-jwt-secret")
	ts := httptest.NewServer(server)
	defer ts.Close()
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "?type=1&secret=" + secret
	for i := 0; i < 3; i++ {
		conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
		if conn != nil {
			conn.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("reconnect %d not forbidden: %v %+v", i, err, resp)
		}
		pending, e := r.GetNodeUninstallBySecret(secret)
		if e != nil || pending == nil {
			t.Fatalf("pending not retained: %+v %v", pending, e)
		}
	}
}
