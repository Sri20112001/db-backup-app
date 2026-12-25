package services

import (
	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Set-based lookups that replace one-query-per-job loops. They take job IDs
// in bulk and run on both PostgreSQL and SQLite.

// maxIDsPerQuery keeps IN lists well below both databases' parameter limits
// (65535 on PostgreSQL, 32766 on SQLite).
const maxIDsPerQuery = 1000

// inChunks calls fn with successive slices of at most maxIDsPerQuery items.
func inChunks[T any](items []T, fn func([]T) error) error {
	for len(items) > 0 {
		n := min(len(items), maxIDsPerQuery)
		if err := fn(items[:n]); err != nil {
			return err
		}
		items = items[n:]
	}
	return nil
}

// ActiveRunStatuses are the states in which a run still occupies its job.
var ActiveRunStatuses = []models.BackupRunStatus{
	models.RunPending, models.RunRunning, models.RunUploading, models.RunVerifying,
}

// latestRuns returns one run per job: the first one matching cond in the given
// order. The inner subquery is a single index probe per job, so the cost does
// not grow with the length of each job's history. cond and order are SQL
// fragments over the alias r and must be constants, never user input.
func latestRuns(db *gorm.DB, jobIDs []uuid.UUID, cond, order string, args ...interface{}) (map[uuid.UUID]models.BackupRun, error) {
	out := make(map[uuid.UUID]models.BackupRun, len(jobIDs))
	err := inChunks(jobIDs, func(ids []uuid.UUID) error {
		var runs []models.BackupRun
		if err := db.Where(`id IN (SELECT (
				SELECT r.id FROM backup_runs r
				WHERE r.backup_job_id = j.id AND r.deleted_at IS NULL AND `+cond+`
				ORDER BY `+order+`, r.id LIMIT 1
			) FROM backup_jobs j WHERE j.id IN ?)`, append(append([]interface{}{}, args...), ids)...).
			Find(&runs).Error; err != nil {
			return err
		}
		for _, r := range runs {
			out[r.BackupJobID] = r
		}
		return nil
	})
	return out, err
}

// LatestCompletedRuns returns each job's most recently completed backup,
// keyed by job ID. Jobs without one are absent.
func LatestCompletedRuns(db *gorm.DB, jobIDs []uuid.UUID) (map[uuid.UUID]models.BackupRun, error) {
	return latestRuns(db, jobIDs, "r.status = ? AND r.completed_at IS NOT NULL", "r.completed_at DESC", models.RunCompleted)
}

// LatestFailedRuns returns each job's most recent failed backup.
func LatestFailedRuns(db *gorm.DB, jobIDs []uuid.UUID) (map[uuid.UUID]models.BackupRun, error) {
	return latestRuns(db, jobIDs, "r.status = ?", "r.created_at DESC", models.RunFailed)
}

// newestRuns returns each job's newest run, whatever its status.
func newestRuns(db *gorm.DB, jobIDs []uuid.UUID) (map[uuid.UUID]models.BackupRun, error) {
	return latestRuns(db, jobIDs, "1 = 1", "r.created_at DESC")
}

// latestRecoveryPoints returns the run retention must never delete for each
// job: the newest COMPLETED one, preferring one that has not failed
// verification so a corrupt backup never displaces the last good one.
func latestRecoveryPoints(db *gorm.DB, jobIDs []uuid.UUID) (map[uuid.UUID]models.BackupRun, error) {
	keep, err := latestRuns(db, jobIDs,
		`r.status = ? AND r.completed_at IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM backup_artifacts a
			WHERE a.backup_run_id = r.id AND a.verification_status = ? AND a.deleted_at IS NULL)`,
		"r.completed_at DESC", models.RunCompleted, models.ArtifactVerifyFail)
	if err != nil {
		return nil, err
	}
	var missing []uuid.UUID
	for _, id := range jobIDs {
		if _, ok := keep[id]; !ok {
			missing = append(missing, id)
		}
	}
	fallback, err := LatestCompletedRuns(db, missing)
	if err != nil {
		return nil, err
	}
	for id, run := range fallback {
		keep[id] = run
	}
	return keep, nil
}

// CompletedRunCounts returns the number of COMPLETED runs per job.
func CompletedRunCounts(db *gorm.DB, jobIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	out := make(map[uuid.UUID]int64, len(jobIDs))
	err := inChunks(jobIDs, func(ids []uuid.UUID) error {
		var rows []struct {
			BackupJobID uuid.UUID
			N           int64
		}
		if err := db.Model(&models.BackupRun{}).
			Select("backup_job_id, COUNT(*) AS n").
			Where("backup_job_id IN ? AND status = ?", ids, models.RunCompleted).
			Group("backup_job_id").Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			out[r.BackupJobID] = r.N
		}
		return nil
	})
	return out, err
}

// jobsWithActiveRun returns the IDs of all jobs that have a run in flight.
func jobsWithActiveRun(db *gorm.DB) (map[uuid.UUID]bool, error) {
	var ids []uuid.UUID
	if err := db.Model(&models.BackupRun{}).Where("status IN ?", ActiveRunStatuses).
		Distinct().Pluck("backup_job_id", &ids).Error; err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
