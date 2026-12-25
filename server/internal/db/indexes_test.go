package db

import (
	"os"
	"regexp"
	"testing"

	"gorm.io/gorm"
)

// Both databases must end up with every index in the shared file: PostgreSQL
// through its migration, SQLite through Migrate.
func TestSharedIndexesExistOnBothDatabases(t *testing.T) {
	src, err := migrationFS.ReadFile(sharedIndexesFile)
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`(?m)^CREATE INDEX IF NOT EXISTS (\w+)`).FindAllStringSubmatch(string(src), -1)
	if len(want) == 0 {
		t.Fatal("no indexes found in " + sharedIndexesFile)
	}
	check := func(t *testing.T, database *gorm.DB, query string) {
		var names []string
		if err := database.Raw(query).Scan(&names).Error; err != nil {
			t.Fatal(err)
		}
		have := map[string]bool{}
		for _, n := range names {
			have[n] = true
		}
		for _, m := range want {
			if !have[m[1]] {
				t.Errorf("missing index %s", m[1])
			}
		}
	}

	t.Run("sqlite", func(t *testing.T) {
		database, err := Connect(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ { // the desktop app migrates at every start
			if err := Migrate(database); err != nil {
				t.Fatalf("start %d: %v", i+1, err)
			}
		}
		check(t, database, "SELECT name FROM sqlite_master WHERE type = 'index'")
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("DATABASE_URL")
		if dsn == "" {
			t.Skip("DATABASE_URL not set — skipping integration test")
		}
		if err := MigrateUp(dsn); err != nil {
			t.Fatal(err)
		}
		database, err := Connect(dsn)
		if err != nil {
			t.Fatal(err)
		}
		check(t, database, "SELECT indexname FROM pg_indexes WHERE schemaname = current_schema()")
	})
}
