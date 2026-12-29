package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

type HealthMonitor struct {
	db                 *gorm.DB
	mailer             *Mailer
	interval           time.Duration
	alertRetentionDays int
	hosted             bool // see config.HostedMode
	stop               chan struct{}
}

func NewHealthMonitor(db *gorm.DB, mailer *Mailer, alertRetentionDays int, hosted bool) *HealthMonitor {
	return &HealthMonitor{
		db:                 db,
		mailer:             mailer,
		interval:           5 * time.Minute,
		alertRetentionDays: alertRetentionDays,
		hosted:             hosted,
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

type thresholdsByOrg map[uuid.UUID]orgThresholds

func (t thresholdsByOrg) of(orgID uuid.UUID) orgThresholds {
	if v, ok := t[orgID]; ok {
		return v
	}
	return orgThresholds{offlineAfter: 3 * time.Minute, missedMult: 2}
}

// loadThresholds reads every org's knobs in one query. Orgs that never saved
// settings are absent and resolve to the defaults through of().
func (h *HealthMonitor) loadThresholds() thresholdsByOrg {
	var all []models.NotificationSettings
	if err := h.db.Find(&all).Error; err != nil {
		log.Warn().Err(err).Msg("health monitor: settings lookup failed, using defaults")
	}
	out := make(thresholdsByOrg, len(all))
	for _, s := range all {
		t := out.of(s.OrganizationID)
		if s.OfflineThresholdMin >= 1 && s.OfflineThresholdMin <= 60 {
			t.offlineAfter = time.Duration(s.OfflineThresholdMin) * time.Minute
		}
		if s.MissedWindowMult >= 1 && s.MissedWindowMult <= 24 {
			t.missedMult = s.MissedWindowMult
		}
		out[s.OrganizationID] = t
	}
	return out
}

// firingAlerts returns all open alerts of one type, grouped by dedup key. The
// keys embed the agent or job ID, so they are unique across organizations.
func (h *HealthMonitor) firingAlerts(typ models.AlertType) map[string][]models.Alert {
	var alerts []models.Alert
	if err := h.db.Where("type = ? AND status = ? AND dedup_key IS NOT NULL", typ, models.AlertFiring).
		Find(&alerts).Error; err != nil {
		log.Warn().Err(err).Str("type", string(typ)).Msg("health monitor: open alert lookup failed")
	}
	out := make(map[string][]models.Alert, len(alerts))
	for _, a := range alerts {
		out[*a.DedupKey] = append(out[*a.DedupKey], a)
	}
	return out
}
