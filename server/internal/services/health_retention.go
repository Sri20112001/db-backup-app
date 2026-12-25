package services

import (
	"errors"
	"os"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// enforceRetention deletes backup runs (and their artifacts/chunks) older
// than retention_days — including the actual archive files for LOCAL storage
// targets. S3/SMB targets have no server-side client yet, so their files are
// left in place and flagged loudly: configure bucket lifecycle/Object Lock
// expiry there until remote deletion lands.
//
// What gets deleted once past cutoff: FAILED and CANCELLED runs (never valid
// recovery points) and COMPLETED runs (whose retention window elapsed).
// In-flight runs are never touched; other statuses don't occur past cutoff.
//
// Each job's latest recovery point is always kept, however old: when backups
// have been failing for longer than the retention window, it is the only copy
// left to restore from. The window itself comes from the effective policy, so
// an attached policy overrides the job's inline retention_days.
func (h *HealthMonitor) enforceRetention() {
	var jobs []models.BackupJob
	h.db.Preload("Policy").Find(&jobs)

	for _, job := range jobs {
		if job.PolicyID != nil && job.Policy == nil {
			// Unknown retention window: deleting on a guess is irreversible.
			log.Warn().Str("job_id", job.ID.String()).
				Msg("retention: attached policy could not be loaded, skipping job")
			continue
		}
		retentionDays := models.EffectivePolicy(&job).RetentionDays
		if retentionDays <= 0 {
			continue // 0 = keep forever
		}
		cutoff := time.Now().AddDate(0, 0, -retentionDays)

		keepID, err := h.latestRecoveryPoint(job.ID)
		if err != nil {
			log.Warn().Err(err).Str("job_id", job.ID.String()).
				Msg("retention: could not determine latest recovery point, skipping job")
			continue
		}

		// Find expired completed runs
		var expiredRuns []models.BackupRun
		h.db.Where("backup_job_id = ? AND status = ? AND completed_at < ? AND id <> ?",
			job.ID, models.RunCompleted, cutoff, keepID).Find(&expiredRuns)

		// Failed/cancelled runs are never recovery points: expire them on the
		// same schedule so history doesn't accumulate noise forever. (Alerts
		// and audit logs already recorded the failure separately.)
		var deadRuns []models.BackupRun
		h.db.Where("backup_job_id = ? AND status IN ? AND completed_at < ?",
			job.ID, []models.BackupRunStatus{models.RunFailed, models.RunCancelled},
			cutoff).Find(&deadRuns)
		expiredRuns = append(expiredRuns, deadRuns...)

		for _, run := range expiredRuns {
			h.deleteRunFiles(run)
			// Delete chunks → artifacts → run in order
			var artifacts []models.BackupArtifact
			h.db.Where("backup_run_id = ?", run.ID).Find(&artifacts)
			for _, a := range artifacts {
				h.db.Where("artifact_id = ?", a.ID).Delete(&models.BackupChunk{})
			}
			h.db.Where("backup_run_id = ?", run.ID).Delete(&models.BackupArtifact{})
			h.db.Delete(&run)
			log.Info().Str("run_id", run.ID.String()).
				Str("job_id", job.ID.String()).
				Str("status", string(run.Status)).
				Msg("retention: deleted expired backup run")
		}
	}
}

// latestRecoveryPoint returns the job's newest COMPLETED run, preferring one
// that has not failed verification so a corrupt backup never displaces the
// last good one. Returns uuid.Nil when the job has no completed run.
func (h *HealthMonitor) latestRecoveryPoint(jobID uuid.UUID) (uuid.UUID, error) {
	completed := func() *gorm.DB {
		return h.db.Where("backup_job_id = ? AND status = ?", jobID, models.RunCompleted).
			Order("completed_at DESC")
	}
	corrupt := h.db.Model(&models.BackupArtifact{}).Select("backup_run_id").
		Where("verification_status = ?", models.ArtifactVerifyFail)

	var run models.BackupRun
	err := completed().Where("id NOT IN (?)", corrupt).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = completed().First(&run).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, nil
	}
	return run.ID, err
}

// deleteRunFiles removes the on-disk archives for an expired run when the
// storage target is LOCAL (the only type the server can reach). Missing
// files are fine (already cleaned); failures are logged, never fatal — the
// DB rows still go away so history stays truthful about retention.
func (h *HealthMonitor) deleteRunFiles(run models.BackupRun) {
	var target models.StorageTarget
	if err := h.db.Where("id = ?", run.StorageTargetID).First(&target).Error; err != nil {
		log.Warn().Err(err).Str("run_id", run.ID.String()).
			Msg("retention: storage target gone, skipping file delete")
		return
	}
	if target.Type != models.StorageLocal {
		log.Warn().
			Str("run_id", run.ID.String()).
			Str("storage", string(target.Type)).
			Str("path", run.StoragePath).
			Msg("retention: remote file left in place (no server-side client) — expire it with bucket lifecycle rules")
		return
	}
	seen := map[string]bool{}
	paths := []string{run.StoragePath}
	var artifacts []models.BackupArtifact
	h.db.Where("backup_run_id = ?", run.ID).Find(&artifacts)
	for _, a := range artifacts {
		paths = append(paths, a.StoragePath)
	}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			log.Warn().Err(err).Str("path", p).Msg("retention: file delete failed")
		}
	}
}

// enforceAlertRetention prunes RESOLVED and ACKNOWLEDGED alerts older than
// the configured retention (ALERT_RETENTION_DAYS, 0 = keep forever).
// FIRING alerts are never pruned — they represent unaddressed problems.
func (h *HealthMonitor) enforceAlertRetention() {
	if h.alertRetentionDays <= 0 {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -h.alertRetentionDays)
	res := h.db.Unscoped().
		Where("status IN ? AND created_at < ?",
			[]models.AlertStatus{models.AlertResolved, models.AlertAcked}, cutoff).
		Delete(&models.Alert{})
	if res.Error != nil {
		log.Warn().Err(res.Error).Msg("alert retention: delete failed")
		return
	}
	if res.RowsAffected > 0 {
		log.Info().Int64("count", res.RowsAffected).
			Int("days", h.alertRetentionDays).
			Msg("alert retention: deleted expired alerts")
	}
}
