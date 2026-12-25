package socket

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadAgentUpgradeLimits(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			fmt.Fprint(w, "binary")
		case "/large":
			fmt.Fprint(w, strings.Repeat("a", 20))
		case "/chunked":
			w.(http.Flusher).Flush()
			fmt.Fprint(w, strings.Repeat("a", 20))
		case "/slow":
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	for _, tc := range []struct {
		path    string
		limit   int64
		timeout time.Duration
		ok      bool
	}{
		{"/ok", 10, time.Second, true}, {"/large", 10, time.Second, false},
		{"/chunked", 10, time.Second, false}, {"/slow", 10, 50 * time.Millisecond, false}, {"/404", 10, time.Second, false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "agent")
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			stage, digest, err := downloadAgentUpgrade(ctx, s.Client(), s.URL+tc.path, p, tc.limit, nil)
			if (err == nil) != tc.ok {
				t.Fatalf("err %v, ok %v", err, tc.ok)
			}
			if tc.ok {
				defer os.Remove(stage)
				b, e := os.ReadFile(stage)
				sum := sha256.Sum256(b)
				if e != nil || string(b) != "binary" || string(digest) != string(sum[:]) {
					t.Fatal("content or hash mismatch")
				}
			}
			files, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".agent.upgrade-*"))
			if !tc.ok && len(files) != 0 {
				t.Fatalf("staging leak: %v", files)
			}
		})
	}
}

func TestBackupAgentBeforeUpgrade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent")
	if err := os.WriteFile(path, []byte("old-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := backupAgentBeforeUpgrade(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path + ".old")
	if err != nil || string(got) != "old-binary" {
		t.Fatalf("backup=%q err=%v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := backupAgentBeforeUpgrade(path); err == nil {
		t.Fatal("missing source accepted")
	}
	if got, err := os.ReadFile(path + ".old"); err != nil || string(got) != "old-binary" {
		t.Fatalf("prior backup damaged: %q %v", got, err)
	}
}

func TestVerifiedUpgradeStopsIfBackupFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-agent")
	payload := []byte("new-agent")
	digest := sha256.Sum256(payload)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/binary" {
			_, _ = w.Write(payload)
			return
		}
		_, _ = fmt.Fprint(w, hex.EncodeToString(digest[:]))
	}))
	defer s.Close()
	err := (&WebSocketReporter{}).handleUpgradeAgentAt(map[string]string{"downloadUrl": s.URL + "/binary", "checksumUrl": s.URL + "/checksum"}, path)
	if err == nil || !strings.Contains(err.Error(), "备份") {
		t.Fatalf("expected backup error: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".missing-agent.upgrade-*"))
	if len(matches) != 0 {
		t.Fatalf("staging file leaked: %v", matches)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected binary: %v", err)
	}
}
