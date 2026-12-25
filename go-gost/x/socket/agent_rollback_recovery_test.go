package socket

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRollbackSuccessfulStartKeepsRecoveryForManualVerification(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "flyx-agent")
	if err := os.WriteFile(binary, []byte("current"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary+".old", []byte("previous"), 0755); err != nil {
		t.Fatal(err)
	}
	target, recovery, err := stageAgentRollback(binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sleep", "systemctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", buildAgentReplacementScript(target, binary, recovery, true))
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v %s", err, out)
	}
	got, err := os.ReadFile(recovery)
	if err != nil || string(got) != "current" {
		t.Fatalf("recovery missing after start: %q %v", got, err)
	}
}

func TestRollbackStartFailureRestoresCurrentExecutable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "flyx-agent")
	backup := binary + ".old"
	state := filepath.Join(dir, "state")
	for p, v := range map[string]string{binary: "current", backup: "previous", state: "running"} {
		if err := os.WriteFile(p, []byte(v), 0755); err != nil {
			t.Fatal(err)
		}
	}
	target, recovery, err := stageAgentRollback(binary)
	if err != nil {
		t.Fatal(err)
	}
	scripts := map[string]string{"sleep": "#!/bin/sh\nexit 0\n", "mktemp": "#!/bin/sh\nexit 1\n", "cp": "#!/bin/sh\nexit 1\n", "systemctl": `#!/bin/sh
if [ "$1" = stop ]; then printf stopped > "$STATE"; exit 0; fi
if [ "$1" = start ]; then
 if [ "$(/bin/cat "$BINARY")" = previous ]; then exit 1; fi
 printf running > "$STATE"; exit 0
fi
exit 2
`}
	for name, content := range scripts {
		if err = os.WriteFile(filepath.Join(bin, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", buildAgentReplacementScript(target, binary, recovery, true))
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin", "STATE="+state, "BINARY="+binary)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected rollback failure: %s", out)
	}
	for p, want := range map[string]string{binary: "current", backup: "previous", state: "running"} {
		got, e := os.ReadFile(p)
		if e != nil || string(got) != want {
			t.Fatalf("%s got=%q err=%v want=%q output=%s", p, got, e, want, out)
		}
	}
	if _, e := os.Stat(recovery); !os.IsNotExist(e) {
		t.Fatalf("recovery stage not removed after recovery: %v", e)
	}
}
