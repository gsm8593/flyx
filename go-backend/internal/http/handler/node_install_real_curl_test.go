package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Real curl and /bin/sh, but the downloaded file is a harmless local fixture.
// Replacing the URL is the only modification to the generated shell.
func TestScriptInstallRealCurlHTTPFailureAndLimit(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatal("curl is required for installer HTTP tests")
	}
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/good":
			fmt.Fprint(w, "#!/bin/sh\nprintf executed > \"$MARKER\"\n")
		case "/error":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "#!/bin/sh\nprintf executed > \"$MARKER\"\n")
		case "/large":
			w.Header().Set("Content-Length", "10485761")
			_, _ = w.Write(make([]byte, 10485761))
		case "/chunked-large":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.(http.Flusher).Flush()
			chunk := make([]byte, 65536)
			for i := 0; i < 161; i++ {
				if _, err := w.Write(chunk); err != nil {
					break
				}
			}
		default:
			t.Error("unexpected fixture path")
		}
	}))
	defer s.Close()
	cmds, err := makeNodeInstallCommands("v1", "127.0.0.1:6365", "synthetic", false, "")
	if err != nil {
		t.Fatal(err)
	}
	originalURL := "https://github.com/" + githubRepo + "/releases/download/v1/install.sh"
	if strings.Count(cmds.Script, originalURL) != 1 {
		t.Fatal("expected source URL exactly once")
	}
	for _, tc := range []struct {
		path string
		ok   bool
	}{{"good", true}, {"error", false}, {"large", false}, {"chunked-large", false}} {
		t.Run(tc.path, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "executed")
			existing := filepath.Join(dir, "install.sh")
			target := filepath.Join(dir, "target")
			if err := os.WriteFile(target, []byte("preserved"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, existing); err != nil {
				t.Fatal(err)
			}
			shell := strings.Replace(cmds.Script, originalURL, s.URL+"/"+tc.path, 1)
			c := exec.Command("/bin/sh", "-c", shell)
			c.Dir = dir
			c.Env = append(os.Environ(), "MARKER="+marker)
			before := requests.Load()
			output, err := c.CombinedOutput()
			if requests.Load() != before+1 {
				t.Fatal("expected HTTP request was not reached")
			}
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected result: %v %s", err, output)
			}
			_, err = os.Stat(marker)
			if (err == nil) != tc.ok {
				t.Fatalf("wrong execution state: %v", err)
			}
			for _, file := range []string{existing, target} {
				data, err := os.ReadFile(file)
				if err != nil || string(data) != "preserved" {
					t.Fatalf("existing file altered: %s", file)
				}
			}
		})
	}
}
