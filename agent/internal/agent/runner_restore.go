package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/backup-saas/agent/internal/storage"
)

// downloadRestoreObject fetches a remote object to a temp file after
// verifying the disk can hold it. Fails fast with INSUFFICIENT_DISK_SPACE
// instead of filling the filesystem mid-download.
func (r *Runner) downloadRestoreObject(ctx context.Context, runID string, store storage.Storage, key string) (string, error) {
	head, err := store.Head(ctx, key)
	if err != nil {
		return "", fmt.Errorf("HEAD %s: %w", key, err)
	}
	tmpDir := os.TempDir()
	if free, err := storage.FreeDiskSpace(tmpDir); err == nil {
		// Object + decrypted copy + restored output can briefly coexist.
		if head.Size > 0 && free < uint64(head.Size)*2 {
			return "", fmt.Errorf("INSUFFICIENT_DISK_SPACE: need ~%d bytes, %d available in %s", head.Size*2, free, tmpDir)
		}
	} else {
		log.Printf("restore %s: disk-space check unavailable (%v), proceeding", runID, err)
	}
	rc, _, err := store.Get(ctx, key)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", key, err)
	}
	defer rc.Close()
	tmp, err := os.CreateTemp(tmpDir, "vg-restore-*.tmp")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(tmp, rc); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", fmt.Errorf("download %s: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	r.wsLog(runID, fmt.Sprintf("downloaded %d bytes", head.Size))
	return tmp.Name(), nil
}

func (r *Runner) pollRestores(ctx context.Context) {
	restores, err := r.client.PendingRestores()
	if err != nil {
		if r.noteRevoked(err) {
			return
		}
		log.Printf("poll restores: %v", err)
		return
	}
	for _, rs := range restores {
		if ctx.Err() != nil {
			return
		}
		claim, err := r.client.ClaimRestore(rs.ID)
		if err != nil {
			if errors.Is(err, errClaimed) {
				continue
			}
			if r.noteRevoked(err) {
				return
			}
			log.Printf("claim restore %s: %v", rs.ID, err)
			continue
		}
		r.executeRestore(ctx, claim)
		return
	}
}

func (r *Runner) failRestore(id, msg string, err error) {
	full := msg
	if err != nil {
		full = fmt.Sprintf("%s: %v", msg, err)
	}
	log.Printf("restore %s FAILED: %s", id, full)
	r.wsLog(id, "FAILED: "+full)
	_ = r.client.UpdateRestoreStatus(id, "FAILED", full)
}

// restoreMongoExport replays a JSON/CSV export (gunzipping first when the
// stored file is compressed) into targetDB. CSV values land as strings —
// callers should surface that caveat, not fail on it.
func (r *Runner) restoreMongoExport(ctx context.Context, mongoURI, target, archivePath, format string) error {
	sqlPath := archivePath
	compressed, err := isGzipFile(archivePath)
	if err != nil {
		return fmt.Errorf("read export: %w", err)
	}
	if compressed {
		tmp, err := os.CreateTemp("", "vg-mongoimport-*.tmp")
		if err != nil {
			return fmt.Errorf("create temp file: %w", err)
		}
		tmpPath := tmp.Name()
		tmp.Close()
		defer os.Remove(tmpPath)
		if err := GunzipFile(archivePath, tmpPath); err != nil {
			return fmt.Errorf("gunzip export: %w", err)
		}
		sqlPath = tmpPath
	}
	if format == "JSON" {
		return RestoreMongoJSON(ctx, mongoURI, target, sqlPath)
	}
	if err := RestoreMongoCSV(ctx, mongoURI, target, sqlPath); err != nil {
		return err
	}
	log.Printf("CSV restore complete: values restored as strings (use ARCHIVE or JSON for exact types)")
	return nil
}

func (r *Runner) executeRestore(ctx context.Context, rs *Restore) {
	log.Printf("restore %s: extracting to %q", rs.ID, rs.DestinationPath)
	r.wsLog(rs.ID, fmt.Sprintf("restore started -> %q", rs.DestinationPath))
	store, err := storageForRestore(rs)
	if err != nil {
		r.failRestore(rs.ID, "storage initialization failed", err)
		return
	}
	if ctx.Err() != nil {
		_ = r.client.UpdateRestoreStatus(rs.ID, "FAILED", "agent shutting down")
		return
	}
	// Remote objects (S3) download to a temp file first: deterministic
	// checksum/decrypt troubleshooting, and a disk-space gate before a
	// single byte moves. LOCAL artifacts stream straight from disk.
	archiveSrc := rs.StoragePath
	if _, isLocal := store.(*storage.LocalStorage); !isLocal {
		tmp, err := r.downloadRestoreObject(ctx, rs.ID, store, rs.StoragePath)
		if err != nil {
			r.failRestore(rs.ID, "download failed", err)
			return
		}
		defer os.Remove(tmp)
		archiveSrc = tmp
	}
	// Decrypt first when the backup was encrypted. The data key arrives with
	// the claim (unwrapped server-side); plaintext never touches the server.
	archivePath := archiveSrc
	if rs.DataKey != "" {
		key, err := base64.StdEncoding.DecodeString(rs.DataKey)
		if err != nil {
			r.failRestore(rs.ID, "bad data key", err)
			return
		}
		decPath := archiveSrc + ".dec"
		if err := DecryptFile(key, archiveSrc, decPath); err != nil {
			r.failRestore(rs.ID, "decrypt failed", err)
			return
		}
		defer os.Remove(decPath)
		archivePath = decPath
		log.Printf("restore %s: decrypted archive", rs.ID)
	}
	if rs.SourceType == "POSTGRES" {
		if rs.TargetDatabase == "" {
			r.failRestore(rs.ID, "POSTGRES restore needs a target database", nil)
			return
		}
		log.Printf("restore %s: pg_restore to %q", rs.ID, rs.TargetDatabase)
		err := RestorePostgres(pgForConn(rs.Connection, r.cfg.PG), rs.TargetDatabase, archivePath)
		clearRestoreConnection(rs)
		if err != nil {
			r.failRestore(rs.ID, "pg_restore failed", err)
			return
		}
		if err := r.client.UpdateRestoreStatus(rs.ID, "COMPLETED", ""); err != nil {
			log.Printf("restore %s: report completion: %v", rs.ID, err)
			return
		}
		log.Printf("restore %s: COMPLETED pg_restore to %s", rs.ID, rs.TargetDatabase)
		return
	}
	if isMssqlSource(rs.SourceType) {
		if rs.TargetDatabase == "" {
			r.failRestore(rs.ID, "SQL Server restore needs a target database", nil)
			return
		}
		log.Printf("restore %s: RESTORE DATABASE to %q", rs.ID, rs.TargetDatabase)
		err := RestoreMssql(ctx, mssqlForConn(rs.Connection, r.cfg.MSSQL), rs.TargetDatabase, archivePath)
		clearRestoreConnection(rs)
		if err != nil {
			r.failRestore(rs.ID, "RESTORE DATABASE failed", err)
			return
		}
		if err := r.client.UpdateRestoreStatus(rs.ID, "COMPLETED", ""); err != nil {
			log.Printf("restore %s: report completion: %v", rs.ID, err)
			return
		}
		log.Printf("restore %s: COMPLETED RESTORE DATABASE to %s", rs.ID, rs.TargetDatabase)
		return
	}
	if rs.SourceType == "MONGODB" {
		target := rs.TargetDatabase
		if target == "" {
			target = rs.SourceDatabase // same-name restore
		}
		if target == "" {
			r.failRestore(rs.ID, "MONGODB restore needs a target database", nil)
			return
		}
		log.Printf("restore %s: mongorestore %q -> %q", rs.ID, rs.SourceDatabase, target)
		mongoURI := mongoURIForConn(rs.Connection, r.cfg.MONGO.URI)
		format := strings.ToUpper(strings.TrimSpace(rs.ExportFormat))
		if format == "" {
			format = "ARCHIVE"
		}
		var rerr error
		var rlabel string
		switch format {
		case "ARCHIVE":
			rlabel = "mongorestore"
			rerr = RestoreMongo(ctx, mongoURI, rs.SourceDatabase, target, archivePath)
		case "JSON", "CSV":
			rlabel = "mongo " + strings.ToLower(format) + " restore"
			rerr = r.restoreMongoExport(ctx, mongoURI, target, archivePath, format)
		default:
			rerr = fmt.Errorf("unknown export_format %q", rs.ExportFormat)
		}
		clearRestoreConnection(rs)
		if rerr != nil {
			r.failRestore(rs.ID, rlabel+" failed", rerr)
			return
		}
		if err := r.client.UpdateRestoreStatus(rs.ID, "COMPLETED", ""); err != nil {
			log.Printf("restore %s: report completion: %v", rs.ID, err)
			return
		}
		log.Printf("restore %s: COMPLETED mongorestore to %s", rs.ID, target)
		return
	}
	lastPush := time.Now()
	written, err := RestoreLocal(archivePath, rs.DestinationPath, func(read, _ int64) {
		if time.Since(lastPush) < 15*time.Second {
			return
		}
		lastPush = time.Now()
		_ = r.client.UpdateRestoreStatus(rs.ID, "RUNNING", "")
	})
	if err != nil {
		r.failRestore(rs.ID, "restore failed", err)
		return
	}
	if err := r.client.UpdateRestoreStatus(rs.ID, "COMPLETED", ""); err != nil {
		log.Printf("restore %s: report completion: %v", rs.ID, err)
		return
	}
	log.Printf("restore %s: COMPLETED %d bytes -> %s", rs.ID, written, rs.DestinationPath)
	r.wsLog(rs.ID, fmt.Sprintf("COMPLETED %d bytes", written))
}
