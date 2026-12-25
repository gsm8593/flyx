package repo

import (
	gsqlite "github.com/glebarez/sqlite"
	"go-backend/internal/security"
	"go-backend/internal/store/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInitialAdminLifecycleNonproduction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonproduction.db")
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "")
	if r, err := Open(path); err == nil {
		r.Close()
		t.Fatal("missing password accepted")
	}
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "X7v4Q9p2")
	if r, err := Open(path); err == nil {
		r.Close()
		t.Fatal("weak password accepted")
	}
	const fixture = "NONPRODUCTION-fixture-password-4739"
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", fixture)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.DB().Create(&model.User{ID: 7, User: "ordinary-fixture", Pwd: "opaque-existing-hash", RoleID: 1, ExpTime: 321, Flow: 22, FlowResetTime: 5, Num: 2, CreatedTime: 123, Status: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := r.DB().Create(&model.User{ID: 12, User: "second-admin-fixture", Pwd: "opaque-admin-hash", RoleID: 0, ExpTime: 987, Flow: 55, FlowResetTime: 2, Num: 4, CreatedTime: 456, Status: 0}).Error; err != nil {
		t.Fatal(err)
	}
	var before []model.User
	if err := r.DB().Order("id").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	if len(before) != 3 || before[0].RoleID != 0 || before[0].User != "admin" {
		t.Fatal("initial admin not created")
	}
	if ok, legacy := security.VerifyPassword(before[0].Pwd, fixture); !ok || legacy || strings.Contains(before[0].Pwd, fixture) {
		t.Fatal("initial password not securely stored")
	}
	r.Close()
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "a-different-fixture-password")
	r, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var unchanged []model.User
	if err := r.DB().Order("id").Find(&unchanged).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, unchanged) {
		t.Fatal("user rows changed when initial password was supplied again")
	}
	r.Close()
	t.Setenv("FLYX_INITIAL_ADMIN_PASSWORD", "")
	r, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var after []model.User
	if err := r.DB().Order("id").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("user rows changed during restart")
	}
}

func TestExistingUsersWithoutAdminArePreservedNonproduction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonproduction.db")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.DB().Model(&model.User{}).Where("id = ?", 1).Updates(map[string]interface{}{"role_id": 1, "user": "ordinary-fixture"}).Error; err != nil {
		t.Fatal(err)
	}
	var before []model.User
	if err := r.DB().Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	r.Close()
	if r, err = Open(path); err == nil {
		r.Close()
		t.Fatal("ordinary-only database accepted")
	}
	// Read rows without executing startup again.
	db, err := gorm.Open(gsqlite.Open("file:"+path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { raw, _ := db.DB(); raw.Close() }()
	var after []model.User
	if err := db.Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("users changed after rejection")
	}
}
