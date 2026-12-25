package socket

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestStageRollbackCopiesBothExecutables(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "flyx-agent")
	backup := binary + ".old"
	if err := os.WriteFile(binary, []byte("current"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("previous"), 0755); err != nil {
		t.Fatal(err)
	}
	staged, recovery, err := stageAgentRollback(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(staged)
	defer os.Remove(recovery)
	for path, want := range map[string]string{binary: "current", backup: "previous", staged: "previous", recovery: "current"} {
		b, e := os.ReadFile(path)
		if e != nil || string(b) != want {
			t.Fatalf("%s got %q %v want %q", path, b, e, want)
		}
	}
	if staged == recovery || filepath.Dir(staged) != dir || filepath.Dir(recovery) != dir {
		t.Fatalf("invalid stage paths: %s %s", staged, recovery)
	}
}

func TestStageRollbackRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "flyx-agent")
	if err := os.WriteFile(binary, []byte("current"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(binary+".old", 0600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, _, err := stageAgentRollback(binary); result <- err }()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("FIFO accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO caused an indefinite blocking open")
	}
}

func TestStageRollbackRejectsInvalidBackup(t *testing.T) {
	for _, mode := range []string{"missing", "empty", "non-executable", "directory", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "flyx-agent")
			backup := binary + ".old"
			if e := os.WriteFile(binary, []byte("current"), 0755); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "empty":
				os.WriteFile(backup, nil, 0755)
			case "non-executable":
				os.WriteFile(backup, []byte("old"), 0600)
			case "directory":
				os.Mkdir(backup, 0700)
			case "symlink":
				os.Symlink(binary, backup)
			}
			stage, recovery, err := stageAgentRollback(binary)
			if err == nil {
				os.Remove(stage)
				os.Remove(recovery)
				t.Fatal("invalid backup accepted")
			}
			got, e := os.ReadFile(binary)
			if e != nil || string(got) != "current" {
				t.Fatalf("current binary changed: %q %v", got, e)
			}
			paths, _ := filepath.Glob(filepath.Join(dir, ".flyx-agent.rollback-*"))
			if len(paths) != 0 {
				t.Fatalf("stage files leaked: %v", paths)
			}
		})
	}
}
