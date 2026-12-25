package repo

import (
	"fmt"
	"os"
	"strings"
	"time"

	"go-backend/internal/security"
	"go-backend/internal/store/model"
	"gorm.io/gorm"
)

// ensureInitialAdmin initializes only an entirely empty user table. Existing
// administrators and all existing user records are left untouched. Cooperating
// PostgreSQL starters serialize this decision; SQLite serializes writes.
func ensureInitialAdmin(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(731638011)").Error; err != nil {
				return fmt.Errorf("lock initial setup: %w", err)
			}
		}
		var admins, users int64
		if err := tx.Model(&model.User{}).Where("role_id = ?", 0).Count(&admins).Error; err != nil {
			return fmt.Errorf("check administrators: %w", err)
		}
		if admins != 0 {
			var enabled int64
			if err := tx.Model(&model.User{}).Where("role_id = ? AND status = ?", 0, 1).Count(&enabled).Error; err != nil {
				return fmt.Errorf("check enabled administrators: %w", err)
			}
			if enabled == 0 {
				return fmt.Errorf("initial setup refused: all administrators are disabled; existing accounts were not changed")
			}
			return nil
		}
		if err := tx.Model(&model.User{}).Count(&users).Error; err != nil {
			return fmt.Errorf("check users: %w", err)
		}
		if users != 0 {
			return fmt.Errorf("initial setup refused: users exist without an administrator")
		}
		password := os.Getenv("FLYX_INITIAL_ADMIN_PASSWORD")
		if path := os.Getenv("FLYX_INITIAL_ADMIN_PASSWORD_FILE"); path != "" {
			if password != "" {
				return fmt.Errorf("configure only one initial password source")
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("cannot read initial administrator password file: %w", err)
			}
			password = strings.TrimSuffix(string(data), "\n")
		}
		if len(password) < 16 || len(password) > 72 || strings.TrimSpace(password) != password {
			return fmt.Errorf("initial setup requires FLYX_INITIAL_ADMIN_PASSWORD of 16 to 72 bytes without leading or trailing whitespace")
		}
		hash, err := security.HashPassword(password)
		if err != nil {
			return fmt.Errorf("cannot hash initial administrator password")
		}
		now := time.Now().UnixMilli()
		admin := model.User{ID: 1, User: "admin", Pwd: hash, RoleID: 0, ExpTime: 2727251700000, Flow: 99999, FlowResetTime: 1, Num: 99999, CreatedTime: now, Status: 1, PasswordChangedAt: now}
		if err := tx.Create(&admin).Error; err != nil {
			return fmt.Errorf("cannot create initial administrator")
		}
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec(`SELECT setval(pg_get_serial_sequence('"user"', 'id'), 1, true)`).Error; err != nil {
				return fmt.Errorf("cannot initialize administrator sequence")
			}
		}
		return nil
	})
}
