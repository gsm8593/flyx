package repo

import (
	"errors"
	"go-backend/internal/store/model"
	"gorm.io/gorm"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInitialAdminCommittedBeforeLaterMigrationFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	original := ensurePostgresIDDefaultsFn
	reached := false
	ensurePostgresIDDefaultsFn = func(*gorm.DB) error { reached = true; return errors.New("injected later migration failure") }
	t.Cleanup(func() { ensurePostgresIDDefaultsFn = original })
	r, err := Open(path)
	if err == nil {
		r.Close()
		t.Fatal("migration failure accepted")
	}
	if !reached || !strings.Contains(err.Error(), "injected later migration failure") {
		t.Fatal("expected migration failure not reached")
	}
	db := hardeningDB(t, path)
	var before []model.User
	if err := db.Find(&before).Error; err != nil || len(before) != 1 {
		t.Fatal("admin not committed before migration failure")
	}
	ensurePostgresIDDefaultsFn = original
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "different-fixture-password-999")
	r, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var after []model.User
	if err := r.DB().Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("retry changed committed user")
	}
}
