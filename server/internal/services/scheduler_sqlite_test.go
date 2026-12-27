package services

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/db"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/google/uuid"
)

// The desktop app runs on SQLite, whose schema comes from the models rather
// than the SQL migrations. Scheduled runs need the same unique index there.
// The index is dropped first to stand in for a database created before it
// was part of the model: starting the server must repair it.
func TestSchedulerFiresOnSQLite(t *testing.T) {
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "vaultguard.db")
	database, err := db.Connect(dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if sqlDB, err := database.DB(); err == nil {
		t.Cleanup(func() { sqlDB.Close() })
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := database.Exec("DROP INDEX IF EXISTS idx_backup_runs_job_scheduled").Error; err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("migrate existing database: %v", err)
	}

	user := testutil.CreateUser(t, database, "sqlite@test.com", "password123")
	org := testutil.CreateOrg(t, database, "SQLite Org", user.ID)
	agent := testutil.CreateAgent(t, database, org.ID, "sqlite-token")
	target := models.StorageTarget{
		Base: models.Base{ID: uuid.New()}, OrganizationID: org.ID,
		Name: "local", Type: models.StorageLocal, Path: t.TempDir(),
	}
	if err := database.Create(&target).Error; err != nil {
		t.Fatalf("create storage: %v", err)
	}
	job := models.BackupJob{
		Base: models.Base{ID: uuid.New()}, OrganizationID: org.ID, AgentID: agent.ID,
		StorageTargetID: target.ID, Name: "nightly", SourceType: models.SourceFilesystem, Enabled: true,
	}
	if err := database.Create(&job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	s := NewScheduler(database, nil)
	boundary := time.Now().UTC().Truncate(time.Minute)
	count := func() (n int64) {
		database.Model(&models.BackupRun{}).Where("backup_job_id = ?", job.ID).Count(&n)
		return n
	}

	s.fire(&job, boundary, s.loadRunState([]models.BackupJob{job}))
	if n := count(); n != 1 {
		t.Fatalf("scheduled run was not created: got %d runs", n)
	}
	// Finish it so only the unique index can stop a repeat of the boundary.
	database.Model(&models.BackupRun{}).Where("backup_job_id = ?", job.ID).Update("status", models.RunCompleted)
	s.fire(&job, boundary, s.loadRunState([]models.BackupJob{job}))
	if n := count(); n != 1 {
		t.Errorf("same boundary fired twice: got %d runs", n)
	}
	s.fire(&job, boundary.Add(time.Minute), s.loadRunState([]models.BackupJob{job}))
	if n := count(); n != 2 {
		t.Errorf("next boundary did not fire: got %d runs", n)
	}
}
