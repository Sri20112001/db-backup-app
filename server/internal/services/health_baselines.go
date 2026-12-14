package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
)

// updateSizeBaselines recomputes the rolling average backup size for each job
// using the last 10 completed runs. This feeds the size anomaly detector in
// the dashboard handler.
func (h *HealthMonitor) updateSizeBaselines() {
	var jobs []models.BackupJob
	h.db.Find(&jobs)
	for _, job := range jobs {
		var sizes []int64
		h.db.Model(&models.BackupRun{}).
			Where("backup_job_id = ? AND status = ? AND bytes_uploaded > 0", job.ID, models.RunCompleted).
			Order("completed_at DESC").Limit(10).
			Pluck("bytes_uploaded", &sizes)
		if len(sizes) < 3 {
			continue // not enough data for a meaningful baseline
		}
		var sum int64
		for _, s := range sizes {
			sum += s
		}
		avg := sum / int64(len(sizes))
		now := time.Now()
		var baseline models.BackupSizeBaseline
		if h.db.Where("backup_job_id = ?", job.ID).First(&baseline).Error != nil {
			h.db.Create(&models.BackupSizeBaseline{
				BackupJobID:   job.ID,
				AvgBytes:      avg,
				SampleCount:   len(sizes),
				LastUpdatedAt: now,
			})
		} else {
			h.db.Model(&baseline).Updates(map[string]interface{}{
				"avg_bytes":       avg,
				"sample_count":    len(sizes),
				"last_updated_at": now,
			})
		}
	}
}
