package contract_test

import (
	"os"
	"testing"
)

// The fixture applies only inside this test binary, using disposable databases.
func TestMain(m *testing.M) {
	_ = os.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "NONPRODUCTION-fixture-password-4739")
	os.Exit(m.Run())
}
