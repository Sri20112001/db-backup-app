package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
)

// Stale-run thresholds. A claimed run is dead once nothing has touched it for
// staleRunAfter: agents name their active run in every heartbeat (each minute)
// and report progress on top, so a working backup is never silent that long,
// however slow it is. agentGoneAfter only decides how the failure is worded.
const (
	staleRunAfter  = 15 * time.Minute
	agentGoneAfter = 3 * time.Minute
)

// checkStaleRuns fails claimed runs nobody is working on any more: the
// agent vanished, or it restarted mid-backup and is online again but has
// forgotten the run. Without this, such a run stays in RUNNING forever and the
// scheduler's in-flight guard wedges the whole job (no future scheduled or
// retry runs fire). Runs fail — never complete — and honor a pending user
// cancel by flipping to CANCELLED instead. PENDING runs are left alone:
// only their owning agent may claim them, and cancel handles them.
func (h *HealthMonitor) checkStaleRuns() {
	var runs []models.BackupRun
	h.db.Where("status IN ? AND updated_at < ?",
		[]models.BackupRunStatus{models.RunRunning, models.RunUploading, models.RunVerifying},
		time.Now().Add(-staleRunAfter)).Find(&runs)
	agentIDs := make([]uuid.UUID, len(runs))
	for i, run := range runs {
		agentIDs[i] = run.AgentID
	}
	lastSeen := make(map[uuid.UUID]*time.Time)
	if err := inChunks(agentIDs, func(ids []uuid.UUID) error {
		var agents []models.Agent
		err := h.db.Select("id", "last_seen_at").Where("id IN ?", ids).Find(&agents).Error
		for _, a := range agents {
			lastSeen[a.ID] = a.LastSeenAt
		}
		return err
	}); err != nil {
		log.Warn().Err(err).Msg("stale runs: agent lookup failed")
	}
	for _, run := range runs {
		seen := lastSeen[run.AgentID]
		online := seen != nil && time.Since(*seen) < agentGoneAfter
		now := time.Now()
		status := models.RunFailed
		title, category := "Backup Failed: agent lost", "AGENT_OFFLINE"
		errMsg := "agent stopped reporting; run marked failed by health monitor"
		if online {
			title, category = "Backup Failed: interrupted", "INTERRUPTED"
			errMsg = "backup was interrupted (the agent may have restarted); run marked failed by health monitor"
		}
		if run.CancelRequested {
			status = models.RunCancelled
			errMsg = "agent stopped reporting after a cancel request; run marked cancelled"
		}
		// Re-check updated_at: a heartbeat or report may have landed since the
		// query above, which means the run is alive after all.
		res := h.db.Model(&models.BackupRun{}).
			Where("id = ? AND status = ? AND updated_at < ?", run.ID, run.Status, now.Add(-staleRunAfter)).
			Updates(map[string]interface{}{
				"status":           status,
				"completed_at":     &now,
				"error_message":    errMsg,
				"failure_category": category,
				"duration_seconds": runDuration(run.StartedAt, now),
			})
		if res.Error != nil {
			log.Warn().Err(res.Error).Str("run_id", run.ID.String()).Msg("stale run transition failed")
			continue
		}
		if res.RowsAffected == 0 {
			continue
		}
		jobID := run.BackupJobID
		// Dedup key = run id: terminal states guarantee one stale transition
		// per run, and a late agent FAILED report for the same run coalesces.
		RaiseAlert(h.db, h.mailer, AlertInput{
			OrgID:        run.OrganizationID,
			Type:         models.AlertBackupFailed,
			Title:        title,
			Message:      errMsg + " (job run " + run.ID.String() + ")",
			BackupJobID:  &jobID,
			AgentID:      &run.AgentID,
			DedupKey:     "backup-failed:run:" + run.ID.String(),
			EmailSubject: "[VaultGuard] " + title,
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
			Bool("agent_online", online).Msg("stale run finalized")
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

	jobIDs := make([]uuid.UUID, len(jobs))
	for i, job := range jobs {
		jobIDs[i] = job.ID
	}
	lastSuccess, err := LatestCompletedRuns(h.db, jobIDs)
	if err != nil {
		// Without this every job would look like it missed its backup.
		log.Warn().Err(err).Msg("missed backups: run lookup failed, skipping this check")
		return
	}
	thresholds := h.loadThresholds()
	firing := h.firingAlerts(models.AlertBackupMissed)
	var caughtUp, stillMissed []models.Alert

	for _, job := range jobs {
		// Effective schedule: a policy cron (or disabled policy) governs
		// here exactly as in the firing path, or missed alerts would use
		// a schedule the scheduler itself ignores.
		eff := models.EffectivePolicy(&job)
		if !eff.Enabled || eff.CronExpr == "" {
			continue
		}

		th := thresholds.of(job.OrganizationID)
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

		dedupKey := "backup-missed:" + job.ID.String()
		open := firing[dedupKey]
		message := "No successful backup within expected window for job: " + job.Name
		if last, ok := lastSuccess[job.ID]; ok && last.CompletedAt.After(since) {
			// Job caught up: auto-resolve the open miss (if any).
			caughtUp = append(caughtUp, open...)
		} else if len(open) == 1 && open[0].Message == message {
			stillMissed = append(stillMissed, open[0])
		} else {
			jobID := job.ID
			RaiseAlert(h.db, h.mailer, AlertInput{
				OrgID:        job.OrganizationID,
				Type:         models.AlertBackupMissed,
				Title:        "Backup Missed",
				Message:      message,
				BackupJobID:  &jobID,
				DedupKey:     dedupKey,
				EmailSubject: "[VaultGuard] Backup Missed: " + job.Name,
				EmailBody:    "No successful backup within the expected window for job: " + job.Name + ".\n\nCheck the agent and storage target.",
			})
			log.Warn().Str("job_id", job.ID.String()).Msg("missed backup detected")
		}
	}
	resolveFiring(h.db, caughtUp)
	repeatFiring(h.db, stillMissed)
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
