package handler

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Real Compose parses a synthetic fixture only; config never starts containers.
func TestInstallCommandsRealComposeConfig(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		if os.Getenv("FLYX_REQUIRE_COMPOSE_TEST") == "1" {
			t.Fatal("Docker Compose required")
		}
		t.Skip("Docker Compose unavailable")
	}
	if out, err := exec.Command(docker, "compose", "version").CombinedOutput(); err != nil {
		t.Fatalf("compose unavailable: %s: %v", out, err)
	}
	old := githubRepo
	githubRepo = "gsm8593/flyx"
	defer func() { githubRepo = old }()
	for _, tc := range []struct{ name, addr, secret string }{
		{"normal", "panel.example:443", "example-secret"},
		{"quotes-dollar", "panel $UNSET '${X}' \\", "test '$HOME' $(touch pwned) `echo no` \n second"},
		{"utf8-controls", "地址:443", "x\t\r\u0001é"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmds, err := makeNodeInstallCommands("1.2.3", tc.addr, tc.secret, false, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range []struct {
				name, command string
				privileged    bool
			}{{"ordinary", cmds.DockerCompose, false}, {"privileged", cmds.DockerComposePrivileged, true}} {
				t.Run(item.name, func(t *testing.T) {
					_, data := runInstallShell(t, item.command)
					dir := t.TempDir()
					file := filepath.Join(dir, "compose.yaml")
					if err := os.WriteFile(file, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
					cmd := exec.Command(docker, "compose", "--project-name", "flyx-fixture", "--env-file", "/dev/null", "-f", file, "config", "--format", "json")
					cmd.Dir = dir
					cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DOCKER_CONFIG=" + dir}
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("compose config rejected synthetic fixture: %v: %s", err, out)
					}
					var doc struct {
						Services map[string]struct {
							Image       string            `json:"image"`
							Environment map[string]string `json:"environment"`
							Privileged  bool              `json:"privileged"`
						} `json:"services"`
					}
					if err := json.Unmarshal(out, &doc); err != nil {
						t.Fatalf("compose JSON: %v", err)
					}
					svc, ok := doc.Services["flyx-agent"]
					if !ok {
						t.Fatal("missing service")
					}
					expected := map[string]string{"FLYX_AGENT_DATA_DIR": "/etc/flyx-agent", "FLYX_AGENT_ADDR": tc.addr, "FLUX_AGENT_ADDR": tc.addr, "FLYX_AGENT_SECRET": tc.secret, "FLUX_AGENT_SECRET": tc.secret}
					// Compose re-escapes literal dollars in config output for reuse as
					// Compose input. Runtime validation below checks the real bytes.
					serialized := make(map[string]string, len(expected))
					for k, v := range expected {
						serialized[k] = strings.ReplaceAll(v, "$", "$$")
					}
					if !reflect.DeepEqual(svc.Environment, serialized) || svc.Image != "ghcr.io/gsm8593/flyx-agent:1.2.3" || svc.Privileged != item.privileged {
						t.Fatal("compose config changed synthetic data")
					}
					if os.Getenv("FLYX_COMPOSE_RUN_FIXTURE") == "1" {
						image := os.Getenv("FLYX_TEST_IMAGE_ID")
						if !strings.HasPrefix(image, "sha256:") || len(image) != 71 {
							t.Fatal("fixture requires exact image ID")
						}
						override := filepath.Join(dir, "override.yaml")
						fixture := "services:\n  flyx-agent:\n    image: " + image + "\n    container_name: !reset null\n    network_mode: none\n    privileged: false\n    cap_add: !reset []\n    volumes: !reset []\n    entrypoint: [python3, -c, 'import json,os; print(json.dumps({k:os.environ.get(k) for k in [\"FLYX_AGENT_DATA_DIR\",\"FLYX_AGENT_ADDR\",\"FLUX_AGENT_ADDR\",\"FLYX_AGENT_SECRET\",\"FLUX_AGENT_SECRET\"]}))']\n    command: []\n"
						if err := os.WriteFile(override, []byte(fixture), 0600); err != nil {
							t.Fatal(err)
						}
						project := "flyxfixture" + strings.TrimPrefix(filepath.Base(dir), "TestInstallCommandsRealComposeConfig")
						// Project names come from an unpredictable temp directory, not user input.
						project = "flyxfixture" + fmt.Sprintf("%x", sha256.Sum256([]byte(project)))[:16]
						run := exec.Command(docker, "compose", "--project-name", project, "--env-file", "/dev/null", "-f", file, "-f", override, "run", "--rm", "--no-deps", "-T", "flyx-agent")
						run.Dir = dir
						run.Env = cmd.Env
						bytes, err := run.Output()
						if err != nil {
							t.Fatalf("isolated compose fixture failed: %v", err)
						}
						var actual map[string]string
						if err := json.Unmarshal(bytes, &actual); err != nil {
							t.Fatal(err)
						}
						if !reflect.DeepEqual(actual, expected) {
							t.Fatal("runtime compose environment changed")
						}
					}
				})
			}
		})
	}
}
