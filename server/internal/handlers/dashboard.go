package handlers

import (
	"math"
	"net/http"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

type DashboardHandler struct {
	db *gorm.DB
}

func NewDashboardHandler(db *gorm.DB) *DashboardHandler {
	return &DashboardHandler{db: db}
}

func (h *DashboardHandler) Overview(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)

	var totalJobs, enabledJobs int64
	h.db.Model(&models.BackupJob{}).Where("organization_id = ?", orgID).Count(&totalJobs)
	h.db.Model(&models.BackupJob{}).Where("organization_id = ? AND enabled = true", orgID).Count(&enabledJobs)

	var agentsOnline, agentsOffline int64
	h.db.Model(&models.Agent{}).Where("organization_id = ? AND status = ?", orgID, models.AgentOnline).Count(&agentsOnline)
	h.db.Model(&models.Agent{}).Where("organization_id = ? AND status = ?", orgID, models.AgentOffline).Count(&agentsOffline)

	var successfulRuns, failedRuns int64
	since := time.Now().Add(-24 * time.Hour)
	h.db.Model(&models.BackupRun{}).Where("organization_id = ? AND status = ? AND created_at > ?", orgID, models.RunCompleted, since).Count(&successfulRuns)
	h.db.Model(&models.BackupRun{}).Where("organization_id = ? AND status = ? AND created_at > ?", orgID, models.RunFailed, since).Count(&failedRuns)

	var totalBytes int64
	h.db.Model(&models.BackupRun{}).
		Where("organization_id = ? AND status = ?", orgID, models.RunCompleted).
		Select("COALESCE(SUM(bytes_uploaded), 0)").Scan(&totalBytes)

	var recentRuns []models.BackupRun
	h.db.Preload("BackupJob").
		Where("organization_id = ?", orgID).
		Order("created_at DESC").
		Limit(10).
		Find(&recentRuns)

	// SLA summary: count jobs that missed their SLA window in the last 24h.
	slaBreaches := h.countSLABreaches(orgID, since)

	// Size anomalies: runs whose uploaded size deviates >50% from the job baseline.
	anomalies := h.detectSizeAnomalies(orgID)

	c.JSON(http.StatusOK, gin.H{
		"total_jobs":      totalJobs,
		"enabled_jobs":    enabledJobs,
		"agents_online":   agentsOnline,
		"agents_offline":  agentsOffline,
		"successful_runs": successfulRuns,
		"failed_runs":     failedRuns,
		"total_bytes":     totalBytes,
		"recent_runs":     asArray(recentRuns),
		"sla_breaches_24h": slaBreaches,
		"size_anomalies":  anomalies,
	})
}

// countSLABreaches returns the number of completed runs in the window that
// exceeded their effective SLATargetMinutes (start-to-completion duration).
func (h *DashboardHandler) countSLABreaches(orgID uuid.UUID, since time.Time) int {
	var jobs []models.BackupJob
	h.db.Preload("Policy").Where("organization_id = ? AND enabled = true", orgID).Find(&jobs)
	limits := make(map[uuid.UUID]int64) // job → longest allowed duration in seconds
	shortest := int64(math.MaxInt64)
	jobIDs := make([]uuid.UUID, 0, len(jobs))
	for _, job := range jobs {
		// Mirror BackupHealth's gating: only enabled jobs with an enabled
		// effective policy count, so both endpoints agree on the fleet.
		eff := models.EffectivePolicy(&job)
		if !eff.Enabled {
			continue
		}
		if target := eff.SLATargetMinutes; target > 0 {
			limits[job.ID] = int64(target) * 60
			shortest = min(shortest, limits[job.ID])
			jobIDs = append(jobIDs, job.ID)
		}
	}
	if len(jobIDs) == 0 {
		return 0
	}
	// Only runs over the shortest limit can be over their own.
	var runs []models.BackupRun
	h.db.Select("backup_job_id", "duration_seconds").
		Where("backup_job_id IN ? AND status = ? AND completed_at > ? AND duration_seconds > ?",
			jobIDs, models.RunCompleted, since, shortest).Find(&runs)
	breaches := 0
	for _, r := range runs {
		if r.DurationSeconds > limits[r.BackupJobID] {
			breaches++
		}
	}
	return breaches
}

// sizeAnomalyDTO describes a single backup run whose size is anomalous.
type sizeAnomalyDTO struct {
	JobID      uuid.UUID `json:"job_id"`
	JobName    string    `json:"job_name"`
	RunID      uuid.UUID `json:"run_id"`
	ActualBytes int64    `json:"actual_bytes"`
	AvgBytes   int64     `json:"avg_bytes"`
	PctChange  int       `json:"pct_change"` // negative = smaller than baseline
}

// detectSizeAnomalies returns runs from the last 7 days whose size deviates
// more than 50% from the rolling average stored in BackupSizeBaseline.
func (h *DashboardHandler) detectSizeAnomalies(orgID uuid.UUID) []sizeAnomalyDTO {
	var runs []struct {
		RunID         uuid.UUID
		BackupJobID   uuid.UUID
		JobName       string
		BytesUploaded int64
		AvgBytes      int64
	}
	// The size condition is a coarse filter so that normal runs stay in the
	// database; the exact thresholds are applied below. CROSS JOIN is a plain
	// join to PostgreSQL and tells SQLite to look runs up per job instead of
	// walking every completed run.
	h.db.Raw(`
		SELECT r.id AS run_id, r.backup_job_id, j.name AS job_name, r.bytes_uploaded, b.avg_bytes
		FROM backup_size_baselines b
		JOIN backup_jobs j ON j.id = b.backup_job_id
		CROSS JOIN backup_runs r
		WHERE r.backup_job_id = b.backup_job_id AND j.organization_id = ? AND j.deleted_at IS NULL
			AND b.deleted_at IS NULL AND b.avg_bytes > 0 AND b.sample_count >= 3
			AND r.deleted_at IS NULL AND r.status = ? AND r.completed_at > ?
			AND (r.bytes_uploaded * 2 < b.avg_bytes OR r.bytes_uploaded > b.avg_bytes * 3)
		ORDER BY r.completed_at DESC`,
		orgID, models.RunCompleted, time.Now().Add(-7*24*time.Hour)).Scan(&runs)

	result := []sizeAnomalyDTO{}
	for _, r := range runs {
		pct := int((r.BytesUploaded - r.AvgBytes) * 100 / r.AvgBytes)
		if pct < -50 || pct > 200 {
			result = append(result, sizeAnomalyDTO{
				JobID:       r.BackupJobID,
				JobName:     r.JobName,
				RunID:       r.RunID,
				ActualBytes: r.BytesUploaded,
				AvgBytes:    r.AvgBytes,
				PctChange:   pct,
			})
		}
	}
	return result
}

var cronParser = cron.NewParser(
	cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

func (h *DashboardHandler) BackupHealth(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)

	var jobs []models.BackupJob
	h.db.Preload("Schedule").Preload("Policy").Where("organization_id = ? AND enabled = true", orgID).Find(&jobs)

	type jobHealth struct {
		JobID            uuid.UUID  `json:"job_id"`
		JobName          string     `json:"job_name"`
		Status           string     `json:"status"`
		LastSuccessAt    *time.Time `json:"last_success_at"`
		LastFailureAt    *time.Time `json:"last_failure_at"`
		RecoveryPoints   int64      `json:"recovery_points"`
		NextRunAt        *time.Time `json:"next_run_at"`
		// SLA fields
		SLATargetMinutes int        `json:"sla_target_minutes"`
		LastDurationSecs int64      `json:"last_duration_seconds"`
		SLAStatus        string     `json:"sla_status"` // OK | BREACH | UNKNOWN
		// RPO fields
		RPOTargetMinutes int        `json:"rpo_target_minutes"`
		ActualRPOMinutes int        `json:"actual_rpo_minutes"` // minutes since last success
		RPOStatus        string     `json:"rpo_status"`         // OK | BREACH | UNKNOWN
		// RTO fields
		RTOTargetMinutes  int       `json:"rto_target_minutes"`
		LastRestoreSecs   int64     `json:"last_restore_seconds"`
		RTOStatus         string    `json:"rto_status"` // OK | BREACH | UNKNOWN | NO_DATA
		// Size anomaly
		SizeAnomalyPct *int        `json:"size_anomaly_pct,omitempty"`
	}

	facts, err := h.loadHealthFacts(orgID, jobs)
	if err != nil {
		// Half the facts would report healthy jobs as failed or never run.
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load backup health"})
		return
	}

	result := make([]jobHealth, 0, len(jobs))
	for _, job := range jobs {
		// Effective settings: a disabled policy pauses health tracking just
		// like a disabled job; schedule and SLA/RPO/RTO targets resolve
		// policy-first so the dashboard never reports stale inline values.
		eff := models.EffectivePolicy(&job)
		if !eff.Enabled {
			continue
		}
		// Zero values (nil ID) when the job has no such run.
		lastSuccess, lastFailure := facts.lastSuccess[job.ID], facts.lastFailure[job.ID]

		// Next scheduled run + freshness window: the "stale" threshold is
		// derived from the job's own cadence (one interval + grace) instead
		// of a flat 25h, so weekly/monthly jobs are not flagged WARNING
		// forever. Falls back to the historical 25h when no cron parses.
		var nextRun *time.Time
		staleAfter := 25 * time.Hour
		if eff.CronExpr != "" {
			if sched, err := cronParser.Parse(eff.CronExpr); err == nil {
				loc := time.UTC
				if eff.Timezone != "" {
					if l, err := time.LoadLocation(eff.Timezone); err == nil {
						loc = l
					}
				}
				t := sched.Next(time.Now().In(loc))
				nextRun = &t
				if following := sched.Next(t); following.After(t) {
					if iv := following.Sub(t); iv > 0 {
						grace := iv / 24
						if grace < 5*time.Minute {
							grace = 5 * time.Minute
						}
						staleAfter = iv + grace
					}
				}
			}
		}

		// Overall health status
		status := "HEALTHY"
		if lastFailure.ID != uuid.Nil && (lastSuccess.ID == uuid.Nil || lastFailure.CreatedAt.After(lastSuccess.CreatedAt)) {
			status = "FAILED" // also when it never succeeded: that is the job that needs attention
		} else if lastSuccess.ID == uuid.Nil {
			status = "UNKNOWN"
		} else if lastSuccess.CompletedAt != nil && time.Since(*lastSuccess.CompletedAt) > staleAfter {
			status = "WARNING"
		}

		// SLA tracking
		slaStatus := "UNKNOWN"
		if eff.SLATargetMinutes > 0 && lastSuccess.ID != uuid.Nil {
			if lastSuccess.DurationSeconds > int64(eff.SLATargetMinutes)*60 {
				slaStatus = "BREACH"
			} else {
				slaStatus = "OK"
			}
		}

		// RPO tracking: minutes since last successful backup
		actualRPO := 0
		rpoStatus := "UNKNOWN"
		if lastSuccess.CompletedAt != nil {
			actualRPO = int(time.Since(*lastSuccess.CompletedAt).Minutes())
			if eff.RPOTargetMinutes > 0 {
				if actualRPO > eff.RPOTargetMinutes {
					rpoStatus = "BREACH"
				} else {
					rpoStatus = "OK"
				}
			}
		}

		// RTO tracking: last restore duration for this job's runs
		rtoStatus := "NO_DATA"
		lastRestoreSecs, restored := facts.lastRestoreSecs[job.ID]
		if restored {
			if eff.RTOTargetMinutes > 0 {
				if lastRestoreSecs > int64(eff.RTOTargetMinutes)*60 {
					rtoStatus = "BREACH"
				} else {
					rtoStatus = "OK"
				}
			} else {
				rtoStatus = "UNKNOWN"
			}
		}

		// Size anomaly for this job
		var sizeAnomalyPct *int
		if avg := facts.avgBytes[job.ID]; avg > 0 && lastSuccess.ID != uuid.Nil {
			pct := int((lastSuccess.BytesUploaded - avg) * 100 / avg)
			if pct < -50 || pct > 200 {
				sizeAnomalyPct = &pct
			}
		}

		jh := jobHealth{
			JobID:            job.ID,
			JobName:          job.Name,
			Status:           status,
			RecoveryPoints:   facts.recoveryPoints[job.ID],
			NextRunAt:        nextRun,
			SLATargetMinutes: eff.SLATargetMinutes,
			LastDurationSecs: lastSuccess.DurationSeconds,
			SLAStatus:        slaStatus,
			RPOTargetMinutes: eff.RPOTargetMinutes,
			ActualRPOMinutes: actualRPO,
			RPOStatus:        rpoStatus,
			RTOTargetMinutes: eff.RTOTargetMinutes,
			LastRestoreSecs:  lastRestoreSecs,
			RTOStatus:        rtoStatus,
			SizeAnomalyPct:   sizeAnomalyPct,
		}
		if lastSuccess.CompletedAt != nil {
			jh.LastSuccessAt = lastSuccess.CompletedAt
		}
		if lastFailure.ID != uuid.Nil {
			jh.LastFailureAt = &lastFailure.CreatedAt
		}
		result = append(result, jh)
	}

	c.JSON(http.StatusOK, result)
}

// healthFacts is everything BackupHealth needs about each job's history,
// loaded with a fixed number of queries however many jobs there are.
type healthFacts struct {
	lastSuccess     map[uuid.UUID]models.BackupRun
	lastFailure     map[uuid.UUID]models.BackupRun
	recoveryPoints  map[uuid.UUID]int64
	lastRestoreSecs map[uuid.UUID]int64
	avgBytes        map[uuid.UUID]int64
}

func (h *DashboardHandler) loadHealthFacts(orgID uuid.UUID, jobs []models.BackupJob) (f healthFacts, err error) {
	jobIDs := make([]uuid.UUID, len(jobs))
	for i, job := range jobs {
		jobIDs[i] = job.ID
	}
	if f.lastSuccess, err = services.LatestCompletedRuns(h.db, jobIDs); err != nil {
		return f, err
	}
	if f.lastFailure, err = services.LatestFailedRuns(h.db, jobIDs); err != nil {
		return f, err
	}
	if f.recoveryPoints, err = services.CompletedRunCounts(h.db, jobIDs); err != nil {
		return f, err
	}

	var restores []struct {
		BackupJobID     uuid.UUID
		DurationSeconds int64
	}
	if err = h.db.Raw(`
		SELECT backup_job_id, duration_seconds FROM (
			SELECT r.backup_job_id, rj.duration_seconds,
				ROW_NUMBER() OVER (PARTITION BY r.backup_job_id ORDER BY rj.completed_at DESC, rj.id) AS pos
			FROM restore_jobs rj
			JOIN backup_runs r ON r.id = rj.backup_run_id
			WHERE rj.organization_id = ? AND rj.status = ? AND rj.deleted_at IS NULL
		) ranked WHERE pos = 1`, orgID, models.RestoreCompleted).Scan(&restores).Error; err != nil {
		return f, err
	}
	f.lastRestoreSecs = make(map[uuid.UUID]int64, len(restores))
	for _, r := range restores {
		f.lastRestoreSecs[r.BackupJobID] = r.DurationSeconds
	}

	var baselines []models.BackupSizeBaseline
	if err = h.db.Where("backup_job_id IN (?) AND sample_count >= 3 AND avg_bytes > 0",
		h.db.Model(&models.BackupJob{}).Select("id").Where("organization_id = ?", orgID)).
		Find(&baselines).Error; err != nil {
		return f, err
	}
	f.avgBytes = make(map[uuid.UUID]int64, len(baselines))
	for _, b := range baselines {
		f.avgBytes[b.BackupJobID] = b.AvgBytes
	}
	return f, nil
}
