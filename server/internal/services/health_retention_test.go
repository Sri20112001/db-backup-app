package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/google/uuid"
)

func retentionFixture(t *testing.T) (*HealthMonitor, models.BackupJob, string) {
	t.Helper()
	database := testutil.OpenDB(t)
	user := testutil.CreateUser(t, database, "retention@test.com", "password123")
	org := testutil.CreateOrg(t, database, "Retention Org", user.ID)
	agent := testutil.CreateAgent(t, database, org.ID, "retention-token-"+uuid.New().String())
	dir := t.TempDir()
	target := models.StorageTarget{
		Base:           models.Base{ID: uuid.New()},
		OrganizationID: org.ID,
		Name:           "retention-target",
		Type:           models.StorageLocal,
		Path:           dir,
	}
	if err := database.Create(&target).Error; err != nil {
		t.Fatalf("create storage: %v", err)
	}
	t.Cleanup(func() { database.Unscoped().Delete(&target) })
	job := models.BackupJob{
		Base:            models.Base{ID: uuid.New()},
		OrganizationID:  org.ID,
		AgentID:         agent.ID,
		StorageTargetID: target.ID,
		Name:            "retention-job",
		SourceType:      models.SourceFilesystem,
		SourcePath:      dir,
		Enabled:         true,
		RetentionDays:   30,
	}
	if err := database.Create(&job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	t.Cleanup(func() {
		database.Unscoped().Where("backup_job_id = ?", job.ID).Delete(&models.BackupRun{})
		database.Unscoped().Where("backup_job_id = ?", job.ID).Delete(&models.BackupArtifact{})
		database.Unscoped().Delete(&job)
	})
	return &HealthMonitor{db: database}, job, dir
}

func seedAgedRun(t *testing.T, h *HealthMonitor, job models.BackupJob, status models.BackupRunStatus, age time.Duration, withArtifact bool) (models.BackupRun, string) {
	t.Helper()
	done := time.Now().Add(-age)
	started := done.Add(-time.Minute)
	run := models.BackupRun{
		Base:            models.Base{ID: uuid.New()},
		OrganizationID:  job.OrganizationID,
		BackupJobID:     job.ID,
		AgentID:         job.AgentID,
		StorageTargetID: job.StorageTargetID,
		Status:          status,
		SourceType:      string(job.SourceType),
		StartedAt:       &started,
		CompletedAt:     &done,
		StoragePath:     filepath.Join(job.SourcePath, "run-"+runIDShort()+".tar"),
	}
	if err := h.db.Create(&run).Error; err != nil {
		t.Fatalf("seed run: %v", err)
	}
	if withArtifact {
		content := []byte("payload-for-" + run.ID.String())
		if err := os.WriteFile(run.StoragePath, content, 0600); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if err := h.db.Create(&models.BackupArtifact{
			Base: models.Base{ID: uuid.New()}, BackupRunID: run.ID,
			Name: "a.tar", Size: int64(len(content)), StoragePath: run.StoragePath,
		}).Error; err != nil {
			t.Fatalf("seed artifact: %v", err)
		}
	}
	return run, run.StoragePath
}

func runIDShort() string { return uuid.New().String()[:8] }

func runExists(t *testing.T, h *HealthMonitor, id uuid.UUID) bool {
	t.Helper()
	var n int64
	h.db.Model(&models.BackupRun{}).Where("id = ?", id).Count(&n)
	return n == 1
}

// Expired FAILED and CANCELLED runs are not recovery points: retention must
// remove them (and their files) on the same schedule as old COMPLETED runs.
func TestRetentionCleansDeadRuns(t *testing.T) {
	h, job, _ := retentionFixture(t)
	old := 31 * 24 * time.Hour

	failed, failedPath := seedAgedRun(t, h, job, models.RunFailed, old, true)
	cancelled, _ := seedAgedRun(t, h, job, models.RunCancelled, old, true)
	completed, completedPath := seedAgedRun(t, h, job, models.RunCompleted, old, true)
	freshFailed, _ := seedAgedRun(t, h, job, models.RunFailed, time.Hour, false)
	// A newer recovery point, so the expired one is not the job's last.
	seedAgedRun(t, h, job, models.RunCompleted, time.Hour, false)

	h.enforceRetention()

	if runExists(t, h, failed.ID) {
		t.Error("expired FAILED run must be deleted")
	}
	if runExists(t, h, cancelled.ID) {
		t.Error("expired CANCELLED run must be deleted")
	}
	if runExists(t, h, completed.ID) {
		t.Error("expired COMPLETED run must be deleted")
	}
	if !runExists(t, h, freshFailed.ID) {
		t.Error("fresh FAILED run must survive (below retention cutoff)")
	}
	for _, p := range []string{failedPath, completedPath} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("expired file must be removed from LOCAL target: %s", p)
		}
	}
	var chunks int64
	h.db.Model(&models.BackupChunk{}).Count(&chunks)
	if chunks != 0 {
		t.Errorf("expected no chunks, got %d", chunks)
	}
}

// Retention is status-aware: in-flight and recent runs of every status survive.
func TestRetentionKeepsLiveRuns(t *testing.T) {
	h, job, _ := retentionFixture(t)

	running, _ := seedAgedRun(t, h, job, models.RunRunning, 0, false)
	h.db.Model(&running).Update("completed_at", nil)
	recentCompleted, _ := seedAgedRun(t, h, job, models.RunCompleted, time.Hour, false)

	h.enforceRetention()

	if !runExists(t, h, running.ID) {
		t.Error("in-flight RUNNING run must survive retention")
	}
	if !runExists(t, h, recentCompleted.ID) {
		t.Error("fresh COMPLETED run must survive retention")
	}
}

// When backups have been failing for longer than the retention window, the
// last completed run is the only thing left to restore from.
func TestRetentionKeepsLastRecoveryPoint(t *testing.T) {
	h, job, _ := retentionFixture(t)

	older, _ := seedAgedRun(t, h, job, models.RunCompleted, 50*24*time.Hour, true)
	last, lastPath := seedAgedRun(t, h, job, models.RunCompleted, 40*24*time.Hour, true)
	seedAgedRun(t, h, job, models.RunFailed, time.Hour, false)

	h.enforceRetention()

	if !runExists(t, h, last.ID) {
		t.Error("last COMPLETED run must survive even past the cutoff")
	}
	if _, err := os.Stat(lastPath); err != nil {
		t.Errorf("last recovery point's file must survive: %v", err)
	}
	if runExists(t, h, older.ID) {
		t.Error("older expired COMPLETED run must still be deleted")
	}
}

// A newer backup that failed verification must not displace the last good one.
func TestRetentionKeepsLastVerifiedOverCorrupt(t *testing.T) {
	h, job, _ := retentionFixture(t)

	good, _ := seedAgedRun(t, h, job, models.RunCompleted, 40*24*time.Hour, true)
	corrupt, _ := seedAgedRun(t, h, job, models.RunCompleted, 35*24*time.Hour, true)
	h.db.Model(&models.BackupArtifact{}).Where("backup_run_id = ?", corrupt.ID).
		Update("verification_status", models.ArtifactVerifyFail)

	h.enforceRetention()

	if !runExists(t, h, good.ID) {
		t.Error("last good run must survive when the newer one is corrupt")
	}
	if runExists(t, h, corrupt.ID) {
		t.Error("expired corrupt run must be deleted")
	}
}

// An attached policy's retention overrides the job's inline 30 days, in both
// directions, and 0 keeps everything.
func TestRetentionFollowsPolicy(t *testing.T) {
	cases := []struct {
		name string
		days int
		age  time.Duration
		kept bool
	}{
		{"longer policy keeps", 365, 40 * 24 * time.Hour, true},
		{"shorter policy deletes", 7, 10 * 24 * time.Hour, false},
		{"zero keeps forever", 0, 400 * 24 * time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, job, _ := retentionFixture(t)
			policy := models.BackupPolicy{
				Base:           models.Base{ID: uuid.New()},
				OrganizationID: job.OrganizationID,
				Name:           "retention-policy",
				Mode:           models.ModeNormal,
				Enabled:        true,
			}
			if err := h.db.Create(&policy).Error; err != nil {
				t.Fatalf("create policy: %v", err)
			}
			t.Cleanup(func() {
				h.db.Model(&models.BackupJob{}).Where("id = ?", job.ID).Update("policy_id", nil)
				h.db.Unscoped().Delete(&policy)
			})
			// Set explicitly: Create would replace a zero with the column default.
			h.db.Model(&policy).Update("retention_days", tc.days)
			h.db.Model(&job).Update("policy_id", policy.ID)

			run, _ := seedAgedRun(t, h, job, models.RunCompleted, tc.age, true)
			seedAgedRun(t, h, job, models.RunCompleted, time.Hour, false)

			h.enforceRetention()

			if got := runExists(t, h, run.ID); got != tc.kept {
				t.Errorf("run kept = %v, want %v", got, tc.kept)
			}
		})
	}
}

// Agents report the paths, so retention must not trust them.
func TestRetentionNeverDeletesOutsideTarget(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		h, job, dir := retentionFixture(t)
		h.hosted = hosted
		run, inside := seedAgedRun(t, h, job, models.RunFailed, 31*24*time.Hour, true)
		outside := filepath.Join(t.TempDir(), "server.conf")
		if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{outside, dir + "/../" + filepath.Base(filepath.Dir(outside)) + "/server.conf"} {
			if err := h.db.Create(&models.BackupArtifact{
				Base: models.Base{ID: uuid.New()}, BackupRunID: run.ID, Name: runIDShort(), StoragePath: p,
			}).Error; err != nil {
				t.Fatal(err)
			}
		}
		h.enforceRetention()
		if runExists(t, h, run.ID) {
			t.Errorf("hosted=%v: expired run must be deleted", hosted)
		}
		if _, err := os.Stat(outside); err != nil {
			t.Errorf("hosted=%v: file outside the target was deleted", hosted)
		}
		if _, err := os.Stat(inside); os.IsNotExist(err) == hosted {
			t.Errorf("hosted=%v: backup inside the target: %v", hosted, err)
		}
	}
}
