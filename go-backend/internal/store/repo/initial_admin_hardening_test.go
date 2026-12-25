package repo

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"go-backend/internal/store/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func hardeningDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open("file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return db
}

func TestDisabledOnlyAdminFailsWithoutUserChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.DB().Model(&model.User{}).Where("id = ?", 1).Update("status", 0).Error; err != nil {
		t.Fatal(err)
	}
	var before []model.User
	if err = r.DB().Order("id").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	r.Close()
	r, err = Open(path)
	if err == nil {
		r.Close()
		t.Fatal("disabled-only administrator accepted")
	}
	if !strings.Contains(err.Error(), "all administrators are disabled") {
		t.Fatalf("unexpected error: %v", err)
	}
	db := hardeningDB(t, path)
	var after []model.User
	if err = db.Order("id").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("disabled account modified")
	}
}

func TestInitialAdminUnexpectedErrorsNeverResetAccounts(t *testing.T) {
	db := hardeningDB(t, filepath.Join(t.TempDir(), "data.db"))
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	original := model.User{ID: 21, User: "existing", Pwd: "opaque", RoleID: 0, Status: 1}
	if err := db.Create(&original).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Query().Before("gorm:query").Register("test:fail-count", func(tx *gorm.DB) { tx.AddError(fmt.Errorf("injected query failure")) }); err != nil {
		t.Fatal(err)
	}
	if err := ensureInitialAdmin(db); err == nil || !strings.Contains(err.Error(), "injected query failure") {
		t.Fatalf("query failure not propagated: %v", err)
	}
	if err := db.Callback().Query().Remove("test:fail-count"); err != nil {
		t.Fatal(err)
	}
	var got model.User
	if err := db.First(&got, 21).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, got) {
		t.Fatal("existing user changed")
	}
	if err := db.Exec(`CREATE TRIGGER fail_user_insert BEFORE INSERT ON user BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	// Trigger is present while an existing administrator is checked; setup must not try an insert.
	if err := ensureInitialAdmin(db); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&got, 21).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, got) {
		t.Fatal("existing user changed with insert trigger")
	}
	if err := db.Delete(&model.User{}, 21).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureInitialAdmin(db); err == nil || !strings.Contains(err.Error(), "cannot create initial administrator") {
		t.Fatalf("insert failure not propagated: %v", err)
	}
	var n int64
	if err := db.Model(&model.User{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("failed insert left account")
	}
}

// Subprocesses share a fresh file, not an in-memory database or a Go process.
func TestInitialAdminSQLiteMultiprocess(t *testing.T) {
	if path := os.Getenv("FLYX_TEST_CHILD_DB"); path != "" {
		db := hardeningDB(t, path)
		if err := os.WriteFile(os.Getenv("FLYX_TEST_READY"), []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			if _, err := os.Stat(os.Getenv("FLYX_TEST_GATE")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("gate timeout")
			}
			time.Sleep(5 * time.Millisecond)
		}
		// Contending starters may fail closed with SQLITE_BUSY; no retries/reset.
		if err := ensureInitialAdmin(db); err != nil {
			t.Log("startup refused under contention")
		}
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "shared.db")
	db := hardeningDB(t, path)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	const n = 8
	children := make([]*exec.Cmd, n)
	for i := 0; i < n; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestInitialAdminSQLiteMultiprocess$")
		cmd.Env = append(os.Environ(), "FLYX_TEST_CHILD_DB="+path, fmt.Sprintf("FLYX_TEST_READY=%s", filepath.Join(dir, fmt.Sprintf("ready-%d", i))), "FLYX_TEST_GATE="+filepath.Join(dir, "go"))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		children[i] = cmd
	}
	defer func() {
		for _, c := range children {
			if c.ProcessState == nil {
				c.Process.Kill()
				c.Wait()
			}
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ready := 0
		for i := 0; i < n; i++ {
			if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("ready-%d", i))); err == nil {
				ready++
			}
		}
		if ready == n {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("children not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("go"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range children {
		if err := c.Wait(); err != nil {
			t.Fatalf("child failed: %v", err)
		}
	}
	var before []model.User
	if err := db.Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || before[0].RoleID != 0 || before[0].Status != 1 {
		t.Fatal("concurrent initialization did not produce exactly one enabled admin")
	}
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "different-fixture-password-999")
	if err := ensureInitialAdmin(db); err != nil {
		t.Fatal(err)
	}
	var after []model.User
	if err := db.Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("restart changed concurrent winner")
	}
}
