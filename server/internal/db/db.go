package db

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/backup-saas/server/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/rs/zerolog/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// IsSQLiteDSN reports whether dsn targets an embedded SQLite database rather
// than PostgreSQL (used by the standalone desktop runtime and local tests).
func IsSQLiteDSN(dsn string) bool {
	s := strings.TrimSpace(dsn)
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "sqlite://") ||
		strings.HasPrefix(lower, "file:") ||
		lower == ":memory:" ||
		strings.HasSuffix(lower, ".db") ||
		strings.HasSuffix(lower, ".sqlite") ||
		strings.HasSuffix(lower, ".sqlite3")
}

func sqlitePath(dsn string) string {
	s := strings.TrimSpace(dsn)
	if len(s) >= 9 && strings.EqualFold(s[:9], "sqlite://") {
		return s[9:]
	}
	return s
}

func Connect(dsn string) (*gorm.DB, error) {
	cfg := &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	}
	if IsSQLiteDSN(dsn) {
		path := sqlitePath(dsn)
		if path != ":memory:" && !strings.HasPrefix(strings.ToLower(path), "file:") {
			if dir := filepath.Dir(path); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return nil, err
				}
			}
		}
		db, err := gorm.Open(sqlite.Open(path), cfg)
		if err != nil {
			return nil, err
		}
		db.Exec("PRAGMA journal_mode=WAL;")
		db.Exec("PRAGMA foreign_keys=ON;")
		db.Exec("PRAGMA busy_timeout=5000;")
		return db, nil
	}
	db, err := gorm.Open(postgres.Open(dsn), cfg)
	if err != nil {
		return nil, err
	}
	return db, nil
}

// Migrate runs GORM AutoMigrate. Reserved for tests and throwaway dev
// databases — production boots through versioned MigrateUp (migrate.go)
// so schema changes stay reviewable, ordered, and reversible.
func Migrate(db *gorm.DB) error {
	log.Info().Msg("running database migrations")
	return db.AutoMigrate(
		&models.Organization{},
		&models.User{},
		&models.OrganizationMember{},
		&models.Agent{},
		&models.EnrollmentToken{},
		&models.Machine{},
		&models.StorageTarget{},
		&models.DatabaseConnection{},
		&models.BackupJob{},
		&models.BackupSchedule{},
		&models.BackupPolicy{},
		&models.BackupRun{},
		&models.BackupArtifact{},
		&models.BackupChunk{},
		&models.RestoreJob{},
		&models.BackupSizeBaseline{},
		&models.Alert{},
		&models.NotificationSettings{},
		&models.UserNotificationPrefs{},
		&models.AuditLog{},
		&models.RefreshToken{},
		&models.S3Region{},
	)
}
