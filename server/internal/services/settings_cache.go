package services

import (
	"errors"
	"time"

	"github.com/backup-saas/server/internal/cache"
	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// settingsCache holds per-org notification settings. Every raised alert reads
// them twice (email routing, webhook) and people change them a few times a
// year. A nil value means the org never saved any.
var settingsCache = cache.New[uuid.UUID, *models.NotificationSettings](time.Minute)

// CachedNotificationSettings returns the org's saved settings, or nil when it
// has none. The result is shared: copy it before changing anything.
func CachedNotificationSettings(db *gorm.DB, orgID uuid.UUID) (*models.NotificationSettings, error) {
	return settingsCache.Get(orgID, func() (*models.NotificationSettings, error) {
		var s models.NotificationSettings
		err := db.First(&s, "organization_id = ?", orgID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &s, nil
	})
}

// InvalidateNotificationSettings must follow every write to the org's settings.
func InvalidateNotificationSettings(orgID uuid.UUID) { settingsCache.Invalidate(orgID) }
