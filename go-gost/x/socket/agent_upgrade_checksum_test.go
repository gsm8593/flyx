package socket

import (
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

func TestVerifyAgentUpgradeChecksum(t *testing.T) {
	actual := sha256.Sum256([]byte("agent binary"))
	digest := hex.EncodeToString(actual[:])
	cases := []struct {
		name      string
		status    int
		body      string
		emptyURL  bool
		wantError bool
	}{
		{name: "bare digest", status: 200, body: digest},
		{name: "sha256sum output", status: 200, body: strings.ToUpper(digest) + "  gost-amd64\n"},
		{name: "missing URL", emptyURL: true, wantError: true},
		{name: "HTTP failure", status: 404, body: digest, wantError: true},
		{name: "empty checksum", status: 200, body: "", wantError: true},
		{name: "malformed checksum", status: 200, body: strings.Repeat("z", 64), wantError: true},
		{name: "checksum mismatch", status: 200, body: strings.Repeat("0", 64), wantError: true},
		{name: "oversized checksum", status: 200, body: digest + strings.Repeat(" ", 5000), wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			u := server.URL
			if tc.emptyURL {
				u = ""
			}
			err := verifyAgentUpgradeChecksum(server.Client(), u, actual[:])
			if (err != nil) != tc.wantError {
				t.Fatalf("error = %v, wantError %v", err, tc.wantError)
			}
		})
	}
}

func TestUpgradeAgentRejectsInvalidChecksumWithoutChangingBinary(t *testing.T) {
	for _, mode := range []string{"missing", "404", "bad", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			binaryPath := filepath.Join(t.TempDir(), "agent")
			original := []byte("existing agent")
			if err := os.WriteFile(binaryPath, original, 0755); err != nil {
				t.Fatal(err)
			}
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				if r.URL.Path == "/binary" {
					_, _ = w.Write([]byte("new agent"))
					return
				}
				if mode == "404" {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				if mode == "bad" {
					_, _ = w.Write([]byte("invalid"))
					return
				}
				_, _ = w.Write([]byte(strings.Repeat("0", 64)))
			}))
			defer srv.Close()
			checksum := srv.URL + "/checksum"
			if mode == "missing" {
				checksum = ""
			}
			err := (&WebSocketReporter{}).handleUpgradeAgentAt(map[string]string{"downloadUrl": srv.URL + "/binary", "checksumUrl": checksum}, binaryPath)
			if err == nil {
				t.Fatal("invalid checksum was accepted")
			}
			if mode == "missing" && hits != 0 {
				t.Fatalf("missing checksum sent %d HTTP requests", hits)
			}
			got, err := os.ReadFile(binaryPath)
			if err != nil || string(got) != string(original) {
				t.Fatalf("original binary changed: %q, %v", got, err)
			}
			matches, err := filepath.Glob(filepath.Join(filepath.Dir(binaryPath), "."+filepath.Base(binaryPath)+".upgrade-*"))
			if err != nil || len(matches) != 0 {
				t.Fatalf("staging files were not cleaned up: %v, %v", matches, err)
			}
			if _, err := os.Stat(binaryPath + ".old"); !os.IsNotExist(err) {
				t.Fatalf("backup should not exist: %v", err)
			}
		})
	}
}

func TestConcurrentUpgradeDoesNotModifyOtherStagedFile(t *testing.T) {
	binaryPath := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(binaryPath, []byte("original"), 0755); err != nil {
		t.Fatal(err)
	}
	// Simulate a previous, already-verified download awaiting async installation.
	staged := filepath.Join(filepath.Dir(binaryPath), ".agent.upgrade-already-verified")
	if err := os.WriteFile(staged, []byte("verified"), 0755); err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/binary" {
			_, _ = w.Write([]byte("new-unverified"))
			return
		}
		close(arrived)
		<-release
		http.Error(w, "missing checksum", http.StatusNotFound)
	}))
	defer srv.Close()
	done := make(chan error, 1)
	go func() {
		done <- (&WebSocketReporter{}).handleUpgradeAgentAt(map[string]string{"downloadUrl": srv.URL + "/binary", "checksumUrl": srv.URL + "/checksum"}, binaryPath)
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("checksum request timed out")
	}
	got, err := os.ReadFile(staged)
	close(release)
	upgradeErr := <-done
	if err != nil || string(got) != "verified" {
		t.Fatalf("previous stage changed: %q, %v", got, err)
	}
	if upgradeErr == nil {
		t.Fatal("unverified upgrade succeeded")
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(binaryPath), ".agent.upgrade-*"))
	if err != nil || len(matches) != 1 || matches[0] != staged {
		t.Fatalf("unexpected staged files: %v, %v", matches, err)
	}
}
