package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installFakeSqlcmd puts a stand-in sqlcmd on PATH. Like the real tool it
// prints SQL errors to stdout and only exits non-zero for them under -b.
// failOn names the statement that fails, with errText as its message.
func installFakeSqlcmd(t *testing.T, failOn, errText string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script stand-in for sqlcmd")
	}
	script := `#!/bin/sh
code=0
for a in "$@"; do
	if [ "$a" = "-b" ]; then code=1; fi
	if [ "$prev" = "-Q" ]; then query="$a"; fi
	prev="$a"
done
case "$query" in *"$FAKE_FAIL"*)
	echo "10 percent processed."
	echo "Msg 9999, Level 16, State 1, Server x, Line 1"
	echo "$FAKE_ERROR"
	exit $code;;
esac
case "$query" in
*"SELECT COUNT"*) echo 3;;
*FILELISTONLY*) printf '%s\n' 'shop|C:\d\shop.mdf|D' 'shop_log|C:\d\shop.ldf|L';;
*SERVERPROPERTY*) printf '%s\n' 'C:\data';;
*DB_ID*) echo 1;;
*"BACKUP DATABASE"*) printf data > "$(echo "$query" | sed "s/.*DISK = N'\([^']*\)'.*/\1/")";;
esac
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sqlcmd"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_FAIL", failOn)
	t.Setenv("FAKE_ERROR", errText)
}

func TestRestoreMssqlReportsSQLErrors(t *testing.T) {
	const inUse = "Exclusive access could not be obtained because the database is in use."
	installFakeSqlcmd(t, "RESTORE DATABASE", inUse)
	err := RestoreMssql(context.Background(), MssqlConfig{Server: "x"}, "shop", "shop.bak")
	if err == nil {
		t.Fatal("a failed RESTORE DATABASE must not be reported as success")
	}
	if !strings.Contains(err.Error(), inUse) || !strings.Contains(err.Error(), "Msg 9999") {
		t.Errorf("error must carry the SQL Server message, got: %v", err)
	}
}

func TestRestoreMssqlSucceeds(t *testing.T) {
	installFakeSqlcmd(t, "nothing fails", "")
	if err := RestoreMssql(context.Background(), MssqlConfig{Server: "x"}, "shop", "shop.bak"); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

// Express edition rejects WITH COMPRESSION; the backup must fall back to an
// uncompressed one, which depends on seeing the text of the SQL error.
func TestBackupMssqlFallsBackWithoutCompression(t *testing.T) {
	installFakeSqlcmd(t, "WITH COMPRESSION", "BACKUP DATABASE WITH COMPRESSION is not supported on Express Edition.")
	p, size, err := BackupMssql(context.Background(), MssqlConfig{Server: "x", BackupDir: t.TempDir()}, "shop", true)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if size == 0 {
		t.Errorf("empty backup at %s", p)
	}
}
