package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
)

// Stale-run thresholds: a claimed run is dead only when BOTH hold, with
// wide margins over the agent's 5-second progress cadence and the 3-minute
// agent-staleness rule. A slow-but-alive agent (fresh heartbeat, recent
// progress) can never trip this.
const (
	staleRunAfter  = 15 * time.Minute
	agentGoneAfter = 3 * time.Minute
)

// checkStaleRuns fails claimed runs whose agent vanished mid-execution.
// Without this, a dead agent leaves its run in RUNNING forever and the
// scheduler's in-flight guard wedges the whole job (no future scheduled or
// retry runs fire). Runs fail — never complete — and honor a pending user
// cancel by flipping to CANCELLED instead. PENDING runs are left alone:
// only their owning agent may claim them, and cancel handles them.
func (h *HealthMonitor) checkStaleRuns() {
	var runs []models.BackupRun
	h.db.Where("status IN ? AND updated_at < ?",
		[]models.BackupRunStatus{models.RunRunning, models.RunUploading, models.RunVerifying},
		time.Now().Add(-staleRunAfter)).Find(&runs)
	for _, run := range runs {
		var agent models.Agent
		if err := h.db.Where("id = ?", run.AgentID).First(&agent).Error; err != nil {
			continue
		}
		if agent.LastSeenAt != nil && time.Since(*agent.LastSeenAt) < agentGoneAfter {
			continue
		}
		now := time.Now()
		status := models.RunFailed
		errMsg := "agent stopped reporting; run marked failed by health monitor"
		if run.CancelRequested {
			status = models.RunCancelled
			errMsg = "agent stopped reporting after a cancel request; run marked cancelled"
		}
		if err := h.db.Model(&models.BackupRun{}).
			Where("id = ? AND status = ?", run.ID, run.Status).
			Updates(map[string]interface{}{
				"status":           status,
				"completed_at":     &now,
				"error_message":    errMsg,
				"failure_category": "AGENT_OFFLINE",
				"duration_seconds": runDuration(run.StartedAt, now),
			}).Error; err != nil {
			log.Warn().Err(err).Str("run_id", run.ID.String()).Msg("stale run transition failed")
			continue
		}
		jobID := run.BackupJobID
		// Dedup key = run id: terminal states guarantee one stale transition
		// per run, and a late agent FAILED report for the same run coalesces.
		RaiseAlert(h.db, h.mailer, AlertInput{
			OrgID:        run.OrganizationID,
			Type:         models.AlertBackupFailed,
			Title:        "Backup Failed: agent lost",
			Message:      errMsg + " (job run " + run.ID.String() + ")",
			BackupJobID:  &jobID,
			AgentID:      &run.AgentID,
			DedupKey:     "backup-failed:run:" + run.ID.String(),
			EmailSubject: "[VaultGuard] Backup Failed: agent lost",
			EmailBody:    errMsg + " (job run " + run.ID.String() + ").",
		})
		realtime.Publish(realtime.DefaultHub, run.OrganizationID.String(), realtime.Event{
			Type: realtime.TypeRun,
			Payload: map[string]interface{}{
				"id": run.ID.String(), "backup_job_id": run.BackupJobID.String(),
				"status": string(status),
			},
		})
		log.Warn().Str("run_id", run.ID.String()).Str("status", string(status)).
			Msg("stale run finalized after agent loss")
	}
}

func runDuration(started *time.Time, now time.Time) int64 {
	if started == nil {
		return 0
	}
	return int64(now.Sub(*started).Seconds())
}

func (h *HealthMonitor) checkMissedBackups() {
	var jobs []models.BackupJob
	h.db.Preload("Schedule").Preload("Policy").Where("enabled = true").Find(&jobs)

	for _, job := range jobs {
		// Effective schedule: a policy cron (or disabled policy) governs
		// here exactly as in the firing path, or missed alerts would use
		// a schedule the scheduler itself ignores.
		eff := models.EffectivePolicy(&job)
		if !eff.Enabled || eff.CronExpr == "" {
			continue
		}

		th := h.loadThresholds(job.OrganizationID)
		// Window: an explicit RPO target wins (the documented contract in
		// models.go — max acceptable data-loss window); otherwise N× the
		// actual cron interval, so the alert fires after one missed window.
		var window time.Duration
		if eff.RPOTargetMinutes > 0 {
			window = time.Duration(eff.RPOTargetMinutes) * time.Minute
		} else {
			window = missedWindow(eff.CronExpr, th.missedMult)
		}
		since := time.Now().Add(-window)

		var count int64
		h.db.Model(&models.BackupRun{}).
			Where("backup_job_id = ? AND status = ? AND completed_at > ?", job.ID, models.RunCompleted, since).
			Count(&count)

		dedupKey := "backup-missed:" + job.ID.String()
		if count == 0 {
			jobID := job.ID
			RaiseAlert(h.db, h.mailer, AlertInput{
				OrgID:        job.OrganizationID,
				Type:         models.AlertBackupMissed,
				Title:        "Backup Missed",
				Message:      "No successful backup within expected window for job: " + job.Name,
				BackupJobID:  &jobID,
				DedupKey:     dedupKey,
				EmailSubject: "[VaultGuard] Backup Missed: " + job.Name,
				EmailBody:    "No successful backup within the expected window for job: " + job.Name + ".\n\nCheck the agent and storage target.",
			})
			log.Warn().Str("job_id", job.ID.String()).Msg("missed backup detected")
		} else {
			// Job caught up: auto-resolve the open miss (if any).
			ResolveAlerts(h.db, job.OrganizationID, models.AlertBackupMissed, dedupKey)
		}
	}
}

// missedWindow computes N× the actual cron interval so the alert fires after
// one missed window regardless of the schedule. Falls back to 25h if the
// expression cannot be parsed.
func missedWindow(expr string, multiplier int) time.Duration {
	if multiplier < 1 {
		multiplier = 2
	}
	parser := cron.NewParser(
		cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
	)
	sched, err := parser.Parse(expr)
	if err != nil {
		return time.Duration(multiplier) * 25 * time.Hour / 2
	}
	now := time.Now()
	next1 := sched.Next(now)
	next2 := sched.Next(next1)
	interval := next2.Sub(next1)
	if interval <= 0 {
		return time.Duration(multiplier) * 25 * time.Hour / 2
	}
	return time.Duration(multiplier) * interval
}
