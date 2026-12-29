package services

import (
	"path"
	"regexp"
	"runtime"
	"strings"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// windowsRoot matches drive-letter (D:\, D:/) and UNC (\\server\share) roots.
var windowsRoot = regexp.MustCompile(`^([A-Za-z]:|\\\\)`)

// pathWithin reports whether p is base itself or sits below it. Both are
// paths on the AGENT's machine, so the agent's conventions apply rather than
// the server's: path/filepath on a Linux server treats D:\Backups\x as a
// single file name.
func pathWithin(base, p string) bool {
	base, p = strings.TrimSpace(base), strings.TrimSpace(p)
	if base == "" || p == "" {
		return false
	}
	if windowsRoot.MatchString(base) || runtime.GOOS == "windows" {
		// Windows accepts both separators and ignores case.
		norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, `\`, "/")) }
		base, p = norm(base), norm(p)
	}
	base, p = path.Clean(base), path.Clean(p)
	return p == base || strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/")
}

// StoragePathAllowed reports whether a path reported by an agent may be
// recorded for a backup on the given target: it must lie inside the target's
// directory. Targets without a directory (S3 without a prefix) take any key.
func StoragePathAllowed(db *gorm.DB, targetID uuid.UUID, p string) bool {
	if p == "" {
		return true
	}
	var target models.StorageTarget
	if err := db.Select("path").Where("id = ?", targetID).First(&target).Error; err != nil || target.Path == "" {
		return true
	}
	return pathWithin(target.Path, p)
}
