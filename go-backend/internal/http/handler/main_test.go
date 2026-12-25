package handler

import (
	"os"
	"testing"
)

// Tests talk to fake GitHub servers; a GITHUB_TOKEN from the environment
// would switch release downloads to the authenticated API path.
func TestMain(m *testing.M) {
	_ = os.Unsetenv("GITHUB_TOKEN")
	_ = os.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "NONPRODUCTION-fixture-password-4739")
	os.Exit(m.Run())
}
