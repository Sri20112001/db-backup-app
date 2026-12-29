package services

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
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

	// Jobs that share a retention window share a cutoff, so each distinct
	// window is one lookup instead of one per job.
	byWindow := map[int][]uuid.UUID{}
	var jobIDs []uuid.UUID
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
		byWindow[retentionDays] = append(byWindow[retentionDays], job.ID)
		jobIDs = append(jobIDs, job.ID)
	}

	keep, err := latestRecoveryPoints(h.db, jobIDs)
	if err != nil {
		log.Warn().Err(err).Msg("retention: could not determine latest recovery points, skipping this pass")
		return
	}

	for retentionDays, ids := range byWindow {
		cutoff := time.Now().AddDate(0, 0, -retentionDays)
		if err := inChunks(ids, func(part []uuid.UUID) error {
			// Failed/cancelled runs are never recovery points: expire them on
			// the same schedule so history doesn't accumulate noise forever.
			// (Alerts and audit logs already recorded the failure separately.)
			var expired []models.BackupRun
			if err := h.db.Where("backup_job_id IN ? AND status IN ? AND completed_at < ?", part,
				[]models.BackupRunStatus{models.RunCompleted, models.RunFailed, models.RunCancelled},
				cutoff).Find(&expired).Error; err != nil {
				return err
			}
			deletable := expired[:0]
			for _, run := range expired {
				if run.Status == models.RunCompleted {
					// Never delete a recovery point unless a newer one is known to stay.
					if kept, ok := keep[run.BackupJobID]; !ok || kept.ID == run.ID {
						continue
					}
				}
				deletable = append(deletable, run)
			}
			return h.deleteRuns(deletable)
		}); err != nil {
			log.Warn().Err(err).Int("retention_days", retentionDays).Msg("retention: pass incomplete, retrying next time")
		}
	}
}

// deleteBatch bounds how many runs lose their files before the matching rows
// are deleted, so an interruption leaves few rows pointing at missing files.
const deleteBatch = 100

// deleteRuns removes expired runs with their files, artifacts and chunks. It
// stops at the first failed query: the rest is picked up on the next pass.
func (h *HealthMonitor) deleteRuns(runs []models.BackupRun) error {
	for len(runs) > 0 {
		n := min(len(runs), deleteBatch)
		batch := runs[:n]
		runs = runs[n:]

		runIDs := make([]uuid.UUID, n)
		targetIDs := make([]uuid.UUID, n)
		for i, run := range batch {
			runIDs[i], targetIDs[i] = run.ID, run.StorageTargetID
		}
		var targets []models.StorageTarget
		if err := h.db.Where("id IN ?", targetIDs).Find(&targets).Error; err != nil {
			return err
		}
		targetByID := make(map[uuid.UUID]models.StorageTarget, len(targets))
		for _, t := range targets {
			targetByID[t.ID] = t
		}
		var artifacts []models.BackupArtifact
		if err := h.db.Where("backup_run_id IN ?", runIDs).Find(&artifacts).Error; err != nil {
			return err
		}
		artifactsByRun := map[uuid.UUID][]models.BackupArtifact{}
		for _, a := range artifacts {
			artifactsByRun[a.BackupRunID] = append(artifactsByRun[a.BackupRunID], a)
		}

		for _, run := range batch {
			target, ok := targetByID[run.StorageTargetID]
			if !ok {
				log.Warn().Str("run_id", run.ID.String()).
					Msg("retention: storage target gone, skipping file delete")
				continue
			}
			deleteRunFiles(run, target, artifactsByRun[run.ID])
		}

		// Delete chunks → artifacts → runs in order
		if err := h.db.Where("artifact_id IN (?)",
			h.db.Model(&models.BackupArtifact{}).Select("id").Where("backup_run_id IN ?", runIDs)).
			Delete(&models.BackupChunk{}).Error; err != nil {
			return err
		}
		if err := h.db.Where("backup_run_id IN ?", runIDs).Delete(&models.BackupArtifact{}).Error; err != nil {
			return err
		}
		if err := h.db.Where("id IN ?", runIDs).Delete(&models.BackupRun{}).Error; err != nil {
			return err
		}
		for _, run := range batch {
			log.Info().Str("run_id", run.ID.String()).
				Str("job_id", run.BackupJobID.String()).
				Str("status", string(run.Status)).
				Msg("retention: deleted expired backup run")
		}
	}
	return nil
}

// deleteRunFiles removes the on-disk archives for an expired run when the
// storage target is LOCAL (the only type the server can reach). Missing
// files are fine (already cleaned); failures are logged, never fatal — the
// DB rows still go away so history stays truthful about retention.
func deleteRunFiles(run models.BackupRun, target models.StorageTarget, artifacts []models.BackupArtifact) {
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
	for _, a := range artifacts {
		paths = append(paths, a.StoragePath)
	}
	root := filepath.Clean(target.Path)
	if target.Path == "" || root == "." || root == string(filepath.Separator) {
		log.Warn().Str("run_id", run.ID.String()).Msg("retention: local target has no safe root, files left in place")
		return
	}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		// Paths come from the agent, so they are not trusted: delete only files
		// inside this target's root directory, never anything else on the disk.
		abs, err := filepath.Abs(p)
		if err != nil || !withinRoot(root, abs) {
			log.Warn().Str("path", p).Str("root", root).Msg("retention: path outside storage root, not deleted")
			continue
		}
		if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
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

// withinRoot reports whether abs is strictly inside root (both already absolute).
func withinRoot(root, abs string) bool {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
