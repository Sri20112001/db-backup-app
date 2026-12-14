package db

import "testing"

func TestSQLiteConnectAndMigrate(t *testing.T) {
	if !IsSQLiteDSN("sqlite://test.db") || !IsSQLiteDSN(":memory:") {
		t.Fatal("expected SQLite DSN detection to return true")
	}
	if IsSQLiteDSN("host=localhost user=postgres dbname=db_backup") {
		t.Fatal("expected Postgres DSN detection to return false")
	}

	gdb, err := Connect(":memory:")
	if err != nil {
		t.Fatalf("Connect(:memory:) failed: %v", err)
	}
	if err := Migrate(gdb); err != nil {
		t.Fatalf("Migrate(SQLite) failed: %v", err)
	}
}
