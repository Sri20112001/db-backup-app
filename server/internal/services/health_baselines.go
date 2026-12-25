package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm/clause"
)

// updateSizeBaselines recomputes the rolling average backup size for each job
// using the last 10 completed runs. This feeds the size anomaly detector in
// the dashboard handler. Jobs with fewer than 3 such runs get no baseline:
// that is not enough data for a meaningful one.
func (h *HealthMonitor) updateSizeBaselines() {
	var rows []struct {
		BackupJobID uuid.UUID
		Total       int64
		N           int
	}
	if err := h.db.Raw(`
		SELECT backup_job_id, CAST(SUM(bytes_uploaded) AS BIGINT) AS total, COUNT(*) AS n
		FROM (
			SELECT r.backup_job_id, r.bytes_uploaded,
				ROW_NUMBER() OVER (PARTITION BY r.backup_job_id ORDER BY r.completed_at DESC) AS pos
			FROM backup_runs r
			JOIN backup_jobs j ON j.id = r.backup_job_id AND j.deleted_at IS NULL
			WHERE r.status = ? AND r.bytes_uploaded > 0 AND r.deleted_at IS NULL
		) recent
		WHERE pos <= 10
		GROUP BY backup_job_id
		HAVING COUNT(*) >= 3`, models.RunCompleted).Scan(&rows).Error; err != nil {
		log.Warn().Err(err).Msg("size baselines: read failed")
		return
	}
	if len(rows) == 0 {
		return
	}
	now := time.Now()
	baselines := make([]models.BackupSizeBaseline, len(rows))
	for i, r := range rows {
		baselines[i] = models.BackupSizeBaseline{
			BackupJobID:   r.BackupJobID,
			AvgBytes:      r.Total / int64(r.N),
			SampleCount:   r.N,
			LastUpdatedAt: now,
		}
	}
	if err := h.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "backup_job_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"avg_bytes", "sample_count", "last_updated_at", "updated_at"}),
	}).CreateInBatches(&baselines, 500).Error; err != nil {
		log.Warn().Err(err).Msg("size baselines: save failed")
	}
}
