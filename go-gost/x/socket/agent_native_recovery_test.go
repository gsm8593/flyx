package socket

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The generated script is run only with an isolated fake service manager and
// disposable files. No host services are touched.
func TestNativeUpgradeFailureRestartsPriorBinary(t *testing.T) {
	for _, scenario := range []string{"stop-fails", "replace-fails", "new-start-fails"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			bindir := filepath.Join(root, "bin")
			if err := os.Mkdir(bindir, 0700); err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(root, "flyx-agent")
			stage := filepath.Join(root, "stage")
			backup := binary + ".old"
			state := filepath.Join(root, "service-state")
			logpath := filepath.Join(root, "calls")
			for p, v := range map[string]string{binary: "old", stage: "new", backup: "old", state: "running"} {
				if err := os.WriteFile(p, []byte(v), 0700); err != nil {
					t.Fatal(err)
				}
			}
			scripts := map[string]string{
				"sleep": "#!/bin/sh\nexit 0\n",
				"systemctl": `#!/bin/sh
printf '%s\n' "$1" >> "$CALL_LOG"
if [ "$1" = stop ]; then printf stopped > "$SERVICE_STATE"; [ "$SCENARIO" != stop-fails ]; exit; fi
if [ "$1" = start ]; then
 if [ "$SCENARIO" = new-start-fails ] && [ "$(/bin/cat "$AGENT_BINARY")" = new ]; then exit 1; fi
 printf running > "$SERVICE_STATE"; exit 0
fi
exit 2
`,
				"mv": `#!/bin/sh
if [ "$SCENARIO" = replace-fails ] && [ "$1" = "$AGENT_STAGE" ]; then exit 1; fi
exec /bin/mv "$@"
`,
			}
			for n, s := range scripts {
				if err := os.WriteFile(filepath.Join(bindir, n), []byte(s), 0700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("/bin/sh", "-c", buildAgentRestartScript(stage, binary))
			cmd.Env = append(os.Environ(), "PATH="+bindir+":/usr/bin:/bin", "SCENARIO="+scenario, "CALL_LOG="+logpath, "SERVICE_STATE="+state, "AGENT_BINARY="+binary, "AGENT_STAGE="+stage)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("failed upgrade reported success: %s", out)
			}
			got, e := os.ReadFile(binary)
			if e != nil || string(got) != "old" {
				t.Fatalf("prior executable not restored: %q %v output=%s", got, e, out)
			}
			got, e = os.ReadFile(state)
			if e != nil || string(got) != "running" {
				t.Fatalf("service not restarted: %q %v output=%s", got, e, out)
			}
			got, e = os.ReadFile(logpath)
			if _, err := os.Stat(stage); !os.IsNotExist(err) && scenario != "new-start-fails" {
				t.Fatalf("staging file not removed: %v", err)
			}
			if e != nil || !strings.Contains(string(got), "start") {
				t.Fatalf("service start not attempted: %q %v", got, e)
			}
		})
	}
}
