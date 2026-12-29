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

// sqliteIndexes are the indexes PostgreSQL got from earlier SQL migrations and
// SQLite, whose schema comes from the models, never had. The newer ones are
// shared: see sharedIndexesFile.
const sqliteIndexes = `
CREATE INDEX IF NOT EXISTS idx_runs_job_status_completed ON backup_runs (backup_job_id, status, completed_at);
CREATE INDEX IF NOT EXISTS idx_runs_agent_status_created ON backup_runs (agent_id, status, created_at);
CREATE INDEX IF NOT EXISTS idx_runs_status_updated ON backup_runs (status, updated_at);
CREATE INDEX IF NOT EXISTS idx_restores_agent_status_created ON restore_jobs (agent_id, status, created_at);
CREATE INDEX IF NOT EXISTS idx_agents_status_last_seen ON agents (status, last_seen_at);
CREATE INDEX IF NOT EXISTS idx_alerts_type_created ON alerts (type, created_at);
CREATE INDEX IF NOT EXISTS idx_alerts_status_created ON alerts (status, created_at);
CREATE INDEX IF NOT EXISTS idx_connections_org_name ON database_connections (organization_id, name) WHERE deleted_at IS NULL;
`

// sharedIndexesFile is written to run unchanged on both databases.
const sharedIndexesFile = "migrations/000015_list_indexes.up.sql"

// Migrate builds the schema from the models with GORM AutoMigrate. The desktop
// app (SQLite) boots through it, as do tests and throwaway dev databases.
// PostgreSQL in production boots through versioned MigrateUp (migrate.go), so
// schema changes stay reviewable, ordered, and reversible.
func Migrate(db *gorm.DB) error {
	log.Info().Msg("running database migrations")
	if err := db.AutoMigrate(
		&models.Organization{},
		&models.User{},
		&models.OrganizationMember{},
		&models.Invitation{},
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
	); err != nil {
		return err
	}
	if db.Dialector.Name() != "sqlite" {
		return nil
	}
	shared, err := migrationFS.ReadFile(sharedIndexesFile)
	if err != nil {
		return err
	}
	if err := db.Exec(sqliteIndexes + string(shared)).Error; err != nil {
		return err
	}
	// Without statistics SQLite assumes every index is equally selective and
	// often picks the one on deleted_at, which matches every live row. The
	// limit keeps this to a few hundred rows per index on a large database.
	return db.Exec("PRAGMA analysis_limit=400; ANALYZE;").Error
}
