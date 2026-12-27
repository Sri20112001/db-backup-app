package testutil

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/backup-saas/server/internal/db"
	"gorm.io/gorm"
)

// OpenSQLite creates an empty database the way the desktop app does. It needs
// no DATABASE_URL, so tests built on it always run.
func OpenSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := db.Connect("sqlite://" + filepath.Join(t.TempDir(), "vaultguard.db"))
	if err != nil {
		t.Fatalf("connect sqlite: %v", err)
	}
	if sqlDB, err := database.DB(); err == nil {
		t.Cleanup(func() { sqlDB.Close() })
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}
	return database
}

// QueryCounter counts the statements a database handle runs.
type QueryCounter struct{ n atomic.Int64 }

// CountQueries starts counting on database, preloads included.
func CountQueries(t *testing.T, database *gorm.DB) *QueryCounter {
	t.Helper()
	q := &QueryCounter{}
	count := func(*gorm.DB) { q.n.Add(1) }
	cb := database.Callback()
	for _, err := range []error{
		cb.Create().After("gorm:create").Register("testutil:count_create", count),
		cb.Query().After("gorm:query").Register("testutil:count_query", count),
		cb.Update().After("gorm:update").Register("testutil:count_update", count),
		cb.Delete().After("gorm:delete").Register("testutil:count_delete", count),
		cb.Row().After("gorm:row").Register("testutil:count_row", count),
		cb.Raw().After("gorm:raw").Register("testutil:count_raw", count),
	} {
		if err != nil {
			t.Fatalf("register query counter: %v", err)
		}
	}
	return q
}

// During returns how many statements fn ran.
func (q *QueryCounter) During(fn func()) int64 {
	before := q.n.Load()
	fn()
	return q.n.Load() - before
}
