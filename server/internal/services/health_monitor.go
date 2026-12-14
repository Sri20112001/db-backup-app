package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type HealthMonitor struct {
	db                 *gorm.DB
	mailer             *Mailer
	interval           time.Duration
	alertRetentionDays int
	stop               chan struct{}
}

func NewHealthMonitor(db *gorm.DB, mailer *Mailer, alertRetentionDays int) *HealthMonitor {
	return &HealthMonitor{
		db:                 db,
		mailer:             mailer,
		interval:           5 * time.Minute,
		alertRetentionDays: alertRetentionDays,
		stop:               make(chan struct{}),
	}
}

func (h *HealthMonitor) Start() { go h.run() }
func (h *HealthMonitor) Stop()  { close(h.stop) }

func (h *HealthMonitor) run() {
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			h.checkAgents()
			h.checkStaleRuns()
			h.checkMissedBackups()
			h.enforceRetention()
			h.enforceAlertRetention()
			h.updateSizeBaselines()
		case <-h.stop:
			return
		}
	}
}

// orgThresholds holds per-org monitor knobs resolved from notification
// settings (defaults when the org never saved any).
type orgThresholds struct {
	offlineAfter time.Duration
	missedMult   int
}

func (h *HealthMonitor) loadThresholds(orgID uuid.UUID) orgThresholds {
	t := orgThresholds{offlineAfter: 3 * time.Minute, missedMult: 2}
	var s models.NotificationSettings
	if err := h.db.First(&s, "organization_id = ?", orgID).Error; err == nil {
		if s.OfflineThresholdMin >= 1 && s.OfflineThresholdMin <= 60 {
			t.offlineAfter = time.Duration(s.OfflineThresholdMin) * time.Minute
		}
		if s.MissedWindowMult >= 1 && s.MissedWindowMult <= 24 {
			t.missedMult = s.MissedWindowMult
		}
	}
	return t
}
