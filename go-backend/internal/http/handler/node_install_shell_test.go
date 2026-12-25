package handler

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type installCall struct {
	Name string            `json:"name"`
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
}

// Only fake executables run; the compose output path is rewritten into t.TempDir.
// The generated shell, quoting, heredoc and arguments are otherwise unchanged.
func runInstallShell(t *testing.T, command string) ([]installCall, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	marker := filepath.Join(dir, "pwned")
	mock := `#!/usr/bin/python3
import json,os,sys
name=os.path.basename(sys.argv[0]); args=sys.argv[1:]
with open(os.environ['TEST_LOG'],'a') as f: f.write(json.dumps({'name':name,'args':args,'env':{k:os.environ.get(k,'') for k in ('VERSION','PROXY_ENABLED','PROXY_URL')}})+'\n')
if name=='curl':
 target=args[args.index('-o')+1]
 with open(target,'w') as f: f.write('#!/usr/bin/python3\n'+open(os.environ['TEST_MOCK']).read().split('\n',1)[1])
 os.chmod(target,0o700)
if name=='docker' and (args[0]=='inspect' or args[:2]==['container','inspect']): sys.exit(1)
`
	mockPath := filepath.Join(dir, "curl")
	if err := os.WriteFile(mockPath, []byte(mock), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"chmod", "docker"} {
		if err := os.Symlink(mockPath, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	// No command can write the real compose location during this fixture.
	composePath := filepath.Join(dir, "opt/docker/flyx-agent/docker-compose.yaml")
	if err := os.Mkdir(dir+"/etc", 0700); err != nil {
		t.Fatal(err)
	}
	command = strings.NewReplacer("/opt/docker", dir+"/opt/docker", "/etc/flyx-agent", dir+"/etc/flyx-agent", "/etc/flux_agent", dir+"/etc/flux_agent").Replace(command)
	if err := exec.Command("/bin/sh", "-c", `touch "$0"`, marker).Run(); err != nil {
		t.Fatalf("side-effect probe failed: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatalf("side-effect probe was not reached: %v", err)
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "TEST_LOG=" + log, "TEST_MOCK=" + mockPath, "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shell failed: %v output=%s", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("payload executed: %v", err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var calls []installCall
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c installCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		for i, v := range c.Args {
			c.Args[i] = strings.ReplaceAll(v, dir+"/etc/", "/etc/")
		}
		calls = append(calls, c)
	}
	data, err := os.ReadFile(composePath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return calls, strings.ReplaceAll(string(data), dir+"/etc/", "/etc/")
}

func TestInstallCommandsShellRoundTrip(t *testing.T) {
	old := githubRepo
	githubRepo = "gsm8593/flyx"
	defer func() { githubRepo = old }()
	for _, tc := range []struct {
		name, version, address, secret, proxy string
		enabled                               bool
	}{
		{"normal", "3.4.0", "panel.example:6365", "normal-secret", "", false},
		{"url-userinfo", "v1", "panel.example:6365", "s", "https://user:password@proxy.example/path", true},
		{"unicode-control", "版本\u2028é", "-panel\u0085", "a	\r\u0001字", "https://例.example", true},
		{"adversarial", "v' $(touch pwned) `touch pwned`;\nEOF\n%q", "-x ' $(touch pwned) `touch pwned`;\nEOF", "-n '%s $(touch pwned) `touch pwned`;\nEOF\n", "-K ' $(touch pwned) `touch pwned`;\nEOF", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commands, err := makeNodeInstallCommands(tc.version, tc.address, tc.secret, tc.enabled, tc.proxy)
			if err != nil {
				t.Fatal(err)
			}
			calls, _ := runInstallShell(t, commands.Script)
			url := "https://github.com/" + githubRepo + "/releases/download/" + tc.version + "/install.sh"
			if tc.enabled {
				url = tc.proxy + "/" + url
			}
			if len(calls) != 3 {
				t.Fatalf("script calls = %d", len(calls))
			}
			if calls[0].Name != "curl" || len(calls[0].Args) != 14 || !reflect.DeepEqual(calls[0].Args[:9], []string{"-g", "-f", "-sS", "-L", "--connect-timeout", "15", "--max-time", "120", "--max-filesize"}) || calls[0].Args[9] != "10485760" || calls[0].Args[10] != "-o" || !strings.HasPrefix(calls[0].Args[11], "/tmp/flyx-install.") || !strings.HasSuffix(calls[0].Args[11], "/install.sh") || calls[0].Args[12] != "--" || calls[0].Args[13] != url {
				t.Fatal("curl argv changed")
			}
			if calls[1].Name != "chmod" || !reflect.DeepEqual(calls[1].Args, []string{"700", calls[0].Args[11]}) {
				t.Fatal("chmod argv changed")
			}
			if calls[2].Name != "install.sh" || !reflect.DeepEqual(calls[2].Args, []string{"-a", tc.address, "-s", tc.secret}) {
				t.Fatal("installer argv changed")
			}
			wantEnabled := "false"
			wantProxy := ""
			if tc.enabled {
				wantEnabled = "true"
				wantProxy = tc.proxy
			}
			if calls[2].Env["VERSION"] != tc.version || calls[2].Env["PROXY_ENABLED"] != wantEnabled || calls[2].Env["PROXY_URL"] != wantProxy {
				t.Fatal("installer environment changed")
			}
			for _, item := range []struct {
				name, cmd           string
				privileged, compose bool
			}{
				{"docker", commands.Docker, false, false}, {"docker-privileged", commands.DockerPrivileged, true, false},
				{"compose", commands.DockerCompose, false, true}, {"compose-privileged", commands.DockerComposePrivileged, true, true},
			} {
				t.Run(item.name, func(t *testing.T) {
					calls, data := runInstallShell(t, item.cmd)
					image := "ghcr.io/gsm8593/flyx-agent:" + tc.version
					if !item.compose {
						if len(calls) != 3 {
							t.Fatalf("docker calls = %d", len(calls))
						}
						if calls[1].Name != "docker" || !reflect.DeepEqual(calls[1].Args, []string{"pull", image}) {
							t.Fatal("pull argv changed")
						}
						args := []string{"run", "-d", "--name", "flyx-agent", "--restart", "unless-stopped", "--network", "host", "--cap-add", "NET_ADMIN"}
						if item.privileged {
							args = append(args, "--privileged")
						}
						args = append(args, "-v", "/etc/flyx-agent:/etc/flyx-agent", "-e", "FLYX_AGENT_DATA_DIR=/etc/flyx-agent", "-e", "FLYX_AGENT_ADDR="+tc.address, "-e", "FLUX_AGENT_ADDR="+tc.address, "-e", "FLYX_AGENT_SECRET="+tc.secret, "-e", "FLUX_AGENT_SECRET="+tc.secret, image)
						if calls[2].Name != "docker" || !reflect.DeepEqual(calls[2].Args, args) {
							t.Fatal("docker run argv changed")
						}
					} else {
						if len(calls) != 3 || calls[0].Name != "docker" || !reflect.DeepEqual(calls[0].Args, []string{"ps", "-a", "--format", "{{.Names}}"}) || calls[1].Name != "chmod" || calls[1].Args[0] != "600" || calls[2].Name != "docker" || !reflect.DeepEqual(calls[2].Args, []string{"compose", "-f", calls[1].Args[1], "up", "-d", "--no-recreate"}) {
							t.Fatal("compose calls changed")
						}
						var doc struct {
							Services map[string]struct {
								Image       string            `yaml:"image"`
								Environment map[string]string `yaml:"environment"`
								Privileged  bool              `yaml:"privileged"`
							} `yaml:"services"`
						}
						if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
							t.Fatalf("invalid compose YAML: %v", err)
						}
						svc := doc.Services["flyx-agent"]
						decode := func(v string) string { return strings.ReplaceAll(v, "$$", "$") }
						if decode(svc.Image) != image || svc.Privileged != item.privileged {
							t.Fatal("compose image/privilege changed")
						}
						for k, v := range map[string]string{"FLYX_AGENT_ADDR": tc.address, "FLUX_AGENT_ADDR": tc.address, "FLYX_AGENT_SECRET": tc.secret, "FLUX_AGENT_SECRET": tc.secret} {
							if decode(svc.Environment[k]) != v {
								t.Fatalf("compose %s changed", k)
							}
						}
					}
				})
			}
		})
	}
}

func TestScriptInstallPreservesCWDAndStopsOnDownloadFailure(t *testing.T) {
	commands, err := makeNodeInstallCommands("v1", "127.0.0.1:6365", "test-secret", false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, failMode := range []string{"no", "download", "oversized"} {
		for _, symlink := range []bool{false, true} {
			failDownload := failMode != "no"
			t.Run(fmt.Sprintf("symlink=%t/failure=%s", symlink, failMode), func(t *testing.T) {
				dir := t.TempDir()
				marker := filepath.Join(dir, "ran")
				reached := filepath.Join(dir, "download-reached")
				target := filepath.Join(dir, "existing-target")
				existing := filepath.Join(dir, "install.sh")
				if err := os.WriteFile(target, []byte("preserve me"), 0600); err != nil {
					t.Fatal(err)
				}
				if symlink {
					if err := os.Symlink(target, existing); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(existing, []byte("preserve me"), 0600); err != nil {
					t.Fatal(err)
				}
				stub := `#!/bin/sh
printf reached > "$REACHED"
while [ "$#" -gt 0 ]; do if [ "$1" = -o ]; then output=$2; shift 2; else shift; fi; done
printf '#!/bin/sh\nprintf ran > "$MARKER"\n' > "$output"
if [ "$FAIL_DOWNLOAD" = oversized ]; then dd if=/dev/zero bs=1048576 count=11 >> "$output" 2>/dev/null; fi
if [ "$FAIL_DOWNLOAD" = download ]; then exit 22; fi
`
				if err := os.WriteFile(filepath.Join(dir, "curl"), []byte(stub), 0700); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("/bin/sh", "-c", commands.Script)
				cmd.Dir = dir
				cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "MARKER=" + marker, "REACHED=" + reached, "FAIL_DOWNLOAD=" + failMode}
				output, runErr := cmd.CombinedOutput()
				if (runErr != nil) != failDownload {
					t.Fatalf("unexpected exit: %v %s", runErr, output)
				}
				if _, err := os.Stat(reached); err != nil {
					t.Fatal("download fault not reached")
				}
				_, markerErr := os.Stat(marker)
				if (markerErr == nil) == failDownload {
					t.Fatalf("wrong installer execution: %v", markerErr)
				}
				for _, path := range []string{target, existing} {
					data, err := os.ReadFile(path)
					if err != nil || string(data) != "preserve me" {
						t.Fatalf("existing file changed: %s", path)
					}
				}
			})
		}
	}
}

func TestInstallCommandsRejectNUL(t *testing.T) {
	old := githubRepo
	defer func() { githubRepo = old }()
	for i := 0; i < 5; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			vals := []string{"v", "address", "secret", "proxy", "owner/repo"}
			vals[i] = "bad\x00secret"
			githubRepo = vals[4]
			got, err := makeNodeInstallCommands(vals[0], vals[1], vals[2], true, vals[3])
			if err == nil || got != (nodeInstallCommands{}) || strings.Contains(err.Error(), "secret") {
				t.Fatal("NUL not rejected safely")
			}
		})
	}
}

func TestInstallCommandsRejectInvalidUTF8(t *testing.T) {
	got, err := makeNodeInstallCommands("v", "address", "private\xff", false, "")
	if err == nil || got != (nodeInstallCommands{}) || strings.Contains(err.Error(), "private") {
		t.Fatal("invalid UTF-8 not rejected safely")
	}
}

func TestInstallCommandsUntrustedRepo(t *testing.T) {
	old := githubRepo
	githubRepo = "O'$(touch pwned)`touch pwned`;/repo"
	defer func() { githubRepo = old }()
	cmds, err := makeNodeInstallCommands("v", "addr", "secret", false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{cmds.Script, cmds.Docker, cmds.DockerPrivileged, cmds.DockerCompose, cmds.DockerComposePrivileged} {
		runInstallShell(t, cmd)
	}
}
