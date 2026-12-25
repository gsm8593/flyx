package socket

import "testing"

func TestAgentMutationGuard(t *testing.T) {
	finish, err := beginAgentMutation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := beginAgentMutation(); err == nil {
		t.Fatal("overlap allowed")
	}
	if err := (&WebSocketReporter{}).handleUpgradeAgent(nil); err == nil {
		t.Fatal("upgrade allowed during mutation")
	}
	if err := (&WebSocketReporter{}).handleRollbackAgent(nil); err == nil {
		t.Fatal("rollback allowed during mutation")
	}
	finish(false)
	finish, err = beginAgentMutation()
	if err != nil {
		t.Fatalf("failed operation did not unlock: %v", err)
	}
	finish(true)
	if _, err := beginAgentMutation(); err == nil {
		t.Fatal("scheduled operation released lock before restart")
	}
	// Real agent restart creates a new process; restore only for isolated tests.
	agentMutationGuard.Unlock()
}
