package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"

	"strings"
	"sync/atomic"
	"testing"

	"go-backend/internal/http/response"
	"go-backend/internal/store/repo"
)

func TestNodeInstallPanelAddress(t *testing.T) {
	var limited atomic.Bool
	var calls atomic.Int32
	fakeGitHub(t, &limited, &calls)
	r, err := repo.Open(filepath.Join(t.TempDir(), "node-install.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	h := New(r, "unit-test-secret")
	nodeID := mustCreateLatencyNode(t, r, "install-node", 0, 0)

	for _, tc := range []struct {
		name    string
		address string
		missing bool
		valid   bool
	}{
		{name: "missing", missing: true},
		{name: "empty"},
		{name: "whitespace", address: " 	\n "},
		{name: "path-only", address: "/api/v1"},
		{name: "nul", address: "panel:6365\x00/path"},
		{name: "backend-url", address: " https://panel.example.com:6365/api/v1/ ", valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.missing {
				if err := r.UpsertConfig("ip", tc.address, 0); err != nil {
					t.Fatal(err)
				}
			}
			for _, mode := range []string{"script", "all"} {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/node/install",
					strings.NewReader(fmt.Sprintf(`{"id":%d,"mode":%q}`, nodeID, mode)))
				rec := httptest.NewRecorder()
				h.nodeInstall(rec, req)
				var out response.R
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if !tc.valid {
					wantError := "面板后端地址"
					if tc.name == "nul" {
						wantError = "NUL"
					}
					if out.Code != -1 || !strings.Contains(out.Msg, wantError) || out.Data != nil {
						t.Fatalf("%s generated command with no address: %+v", mode, out)
					}
					if calls.Load() != 0 {
						t.Fatal("looked up releases before validating the panel address")
					}
					continue
				}
				if out.Code != 0 || !strings.Contains(rec.Body.String(), "panel.example.com:6365") {
					t.Fatalf("%s: %s", mode, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "https://panel.example.com:6365/api/v1/") {
					t.Fatalf("%s did not normalize backend URL: %s", mode, rec.Body.String())
				}
			}
		})
	}
}

func TestNodeInstallFreshContainerModes(t *testing.T) {
	var limited atomic.Bool
	var calls atomic.Int32
	fakeGitHub(t, &limited, &calls)
	r, err := repo.Open(filepath.Join(t.TempDir(), "node-install-containment.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	h := New(r, "unit-test-secret")
	id := mustCreateLatencyNode(t, r, "install-node", 0, 0)
	if err := r.UpsertConfig("ip", "panel.example:6365", 0); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"docker", "docker-compose", "DOCKER", " Docker-Compose "} {
		for _, privileged := range []bool{false, true} {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/node/install", strings.NewReader(fmt.Sprintf(`{"id":%d,"mode":%q,"privileged":%t}`, id, mode, privileged)))
			rec := httptest.NewRecorder()
			h.nodeInstall(rec, req)
			var out response.R
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			cmd, ok := out.Data.(string)
			if out.Code != 0 || !ok || !strings.Contains(cmd, "ghcr.io/gsm8593/flyx-agent:") || strings.Contains(cmd, "docker rm") || (strings.Contains(cmd, "--privileged") || strings.Contains(cmd, "privileged: true")) != privileged {
				t.Fatal("incorrect fresh command", mode)
			}
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/node/install", strings.NewReader(fmt.Sprintf(`{"id":%d,"mode":"all"}`, id)))
	rec := httptest.NewRecorder()
	h.nodeInstall(rec, req)
	var out struct {
		Code int                 `json:"code"`
		Data nodeInstallCommands `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != 0 || out.Data.Script == "" || out.Data.Docker == "" || out.Data.DockerPrivileged == "" || out.Data.DockerCompose == "" || out.Data.DockerComposePrivileged == "" {
		t.Fatalf("incorrect install commands: %+v", out)
	}
	if calls.Load() == 0 {
		t.Fatal("positive control did not resolve a release")
	}
}

func TestDockerInstallRefusesExistingOrUnknown(t *testing.T) {
	for _, command := range []string{dockerInstallCommand("3.4.0", "panel", "test", false), dockerComposeInstallCommand("3.4.0", "panel", "test", false)} {
		for _, state := range []string{"flyx-agent", "flux_agent", "unavailable", "config", "existing-compose", "pull-error"} {
			dir := t.TempDir()
			script := strings.NewReplacer("/etc/", dir+"/etc/", "/opt/", dir+"/opt/").Replace(command)
			if state == "pull-error" && strings.Contains(command, "compose -f") {
				continue
			}
			if err := os.WriteFile(dir+"/docker", []byte(`#!/bin/sh
case "$1" in
 ps) case "$STATE" in unavailable) exit 2;; config|existing-compose|pull-error) exit 0;; *) echo "$STATE";; esac;;
 pull) [ "$STATE" = pull-error ] && exit 1; touch "$OUT";;
 *) touch "$OUT";; esac`), 0700); err != nil {
				t.Fatal(err)
			}
			if state == "config" || state == "existing-compose" {
				path := dir + "/etc/flyx-agent"
				if state == "existing-compose" {
					path = dir + "/opt/docker/flyx-agent"
				}
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "STATE=" + state, "OUT=" + dir + "/bad"}
			if cmd.Run() == nil {
				t.Fatal(state)
			}
			if _, err := os.Stat(dir + "/bad"); !os.IsNotExist(err) {
				t.Fatal("unexpected mutation", state)
			}
		}
	}
}

func TestDockerInstallCommandPrivileged(t *testing.T) {
	plain := dockerInstallCommand("3.4.0", "panel.example.com:6365", "s3cret", false)
	if strings.Contains(plain, "--privileged") {
		t.Errorf("unexpected --privileged in %s", plain)
	}

	privileged := dockerInstallCommand("3.4.0", "panel.example.com:6365", "s3cret", true)
	want := strings.Replace(plain, "--cap-add NET_ADMIN", "--cap-add NET_ADMIN --privileged", 1)
	if privileged != want {
		t.Fatalf("privileged command changed unexpected arguments:\n got: %s\nwant: %s", privileged, want)
	}
}

func TestDockerComposeInstallCommand(t *testing.T) {
	old := githubRepo
	githubRepo = "gsm8593/flyx"
	defer func() { githubRepo = old }()

	cmd := dockerComposeInstallCommand("3.4.0", "panel.example.com:6365", "s3cret", false)
	for _, want := range []string{
		"mkdir /opt/docker/flyx-agent",
		"(umask 077 && cat > /opt/docker/flyx-agent/docker-compose.yaml) <<'EOF'",
		"/opt/docker/flyx-agent/docker-compose.yaml",
		`image: "ghcr.io/gsm8593/flyx-agent:3.4.0"`,
		"container_name: flyx-agent",
		"restart: unless-stopped",
		"network_mode: host",
		"      - NET_ADMIN",
		"      - /etc/flyx-agent:/etc/flyx-agent",
		`FLYX_AGENT_DATA_DIR: "/etc/flyx-agent"`,
		`FLYX_AGENT_ADDR: "panel.example.com:6365"`,
		`FLUX_AGENT_ADDR: "panel.example.com:6365"`,
		`FLYX_AGENT_SECRET: "s3cret"`,
		`FLUX_AGENT_SECRET: "s3cret"`,
		"chmod 600 /opt/docker/flyx-agent/docker-compose.yaml",
		"docker ps -a",
		"docker compose -f /opt/docker/flyx-agent/docker-compose.yaml up -d",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("missing %q in %s", want, cmd)
		}
	}
	if strings.Contains(cmd, "privileged: true") {
		t.Errorf("unexpected privileged mode in %s", cmd)
	}
	for _, unwanted := range []string{
		"/opt/docker/docker-compose.yaml",
		"container_name: flux_agent",
		"/etc/flux_agent:/etc/flux_agent",
		"image: ghcr.io/gsm8593/flux-agent:3.4.0",
	} {
		if strings.Contains(cmd, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, cmd)
		}
	}

	privileged := dockerComposeInstallCommand("3.4.0", "panel.example.com:6365", "s3cret", true)
	if !strings.Contains(privileged, "    privileged: true") {
		t.Errorf("missing privileged mode in %s", privileged)
	}
}

func TestDockerComposeInstallChecksLegacyContainerBeforeWriting(t *testing.T) {
	cmd := dockerComposeInstallCommand("3.4.0", "panel.example.com:6365", "s3cret", false)
	legacy := strings.Index(cmd, "docker ps -a")
	write := strings.Index(cmd, "cat > /opt/docker/flyx-agent/docker-compose.yaml")
	if legacy < 0 || write < 0 || legacy > write {
		t.Fatalf("a refused install must not leave a compose file behind:\n%s", cmd)
	}
}

// The heredoc must be a Compose file that delivers the panel address and
// secret unchanged, even with characters Compose or YAML treat specially.
func TestDockerComposeInstallFileParses(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose is not installed")
	}
	const secret = `a$b${HOME}"c'\\d`
	const addr = "panel.example.com:6365"
	cmd := dockerComposeInstallCommand("3.4.0", addr, secret, true)
	start := strings.Index(cmd, "<<'EOF'\n")
	end := strings.Index(cmd, "\nEOF\n")
	if start < 0 || end < start {
		t.Fatalf("no compose heredoc in %s", cmd)
	}
	path := filepath.Join(t.TempDir(), "docker-compose.yaml")
	if err := os.WriteFile(path, []byte(cmd[start+len("<<'EOF'\n"):end+1]), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("docker", "compose", "-f", path, "config", "--format", "json").CombinedOutput()
	if err != nil {
		t.Fatalf("docker compose config: %v\n%s", err, out)
	}
	var cfg struct {
		Services map[string]struct {
			Privileged  bool              `json:"privileged"`
			Environment map[string]string `json:"environment"`
		} `json:"services"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	svc := cfg.Services["flyx-agent"]
	if !svc.Privileged {
		t.Error("privileged switch lost")
	}
	for key, want := range map[string]string{
		"FLYX_AGENT_SECRET": secret, "FLUX_AGENT_SECRET": secret,
		"FLYX_AGENT_ADDR": addr, "FLUX_AGENT_ADDR": addr,
	} {
		// `config` escapes "$" again so its output reads back the same; an
		// unescaped "$" would have been interpolated away instead.
		if got := strings.ReplaceAll(svc.Environment[key], "$$", "$"); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}
