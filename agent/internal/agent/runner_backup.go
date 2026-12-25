package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/backup-saas/agent/internal/storage"
)

func (r *Runner) executeBackup(ctx context.Context, runID string, job *JobConfig) {
	log.Printf("run %s: starting backup job %q (%s)", runID, job.Name, job.SourceType)
	r.wsLog(runID, fmt.Sprintf("starting backup job %q (%s)", job.Name, job.SourceType))
	if r.cancelledByUser(runID, false) {
		r.cancelRun(runID)
		return
	}

	// Apply a per-job timeout so a hung dump/upload never blocks the agent
	// indefinitely. Configurable via AGENT_JOB_TIMEOUT (default 6h).
	timeout := r.cfg.JobTimeout
	if timeout <= 0 {
		timeout = 6 * time.Hour
	}
	jobCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx = jobCtx
	r.setActive(ctx, runID)
	defer r.clearActive()

	if job.SourceType != "FILESYSTEM" && job.SourceType != "POSTGRES" && job.SourceType != "MONGODB" && !isMssqlSource(job.SourceType) {
		r.failRun(runID, fmt.Sprintf("source type %s is not supported by agent v%s (supported: FILESYSTEM, POSTGRES, MONGODB, MSSQL_SERVER)", job.SourceType, Version), nil)
		return
	}
	// Storage provider for this job. Unknown/misconfigured targets fail
	// here — before the backup runs, never after the payload is produced.
	store, err := storageForJob(job)
	if err != nil {
		r.failRun(runID, "storage initialization failed", err)
		return
	}
	if ctx.Err() != nil {
		r.failRun(runID, "agent shutting down", nil)
		return
	}

	lastPush := time.Now()
	cancelSeen := false
	progress := func(read, _ int64) {
		if time.Since(lastPush) < 5*time.Second {
			return
		}
		lastPush = time.Now()
		// Progress doubles as heartbeat (keeps the agent ONLINE) and as a
		// cancellation check: the server answers every report with the
		// current cancel_requested flag.
		if cancel, _ := r.client.UpdateRunStatus(runID, RunStatusUpdate{Status: "RUNNING", BytesRead: read}); r.cancelledByUser(runID, cancel) {
			cancelSeen = true
		}
	}

	payloadPath, bytesRead, bytesCompressed, payloadChecksum, ok := r.produceBackupPayload(ctx, runID, job, progress)
	if !ok {
		return
	}
	defer os.Remove(payloadPath)

	// Post-backup data check: a zero-byte payload means the backup produced
	// nothing despite passing pre-checks — fail loudly instead of storing it.
	if size, err := payloadSize(payloadPath); err != nil || size == 0 {
		r.failRun(runID, "backup produced an empty payload (no data)", err)
		return
	}

	// Cooperative cancel: the user may have cancelled while we worked
	// (HTTP flag or instant socket command). Drop the payload and report
	// CANCELLED instead of storing it.
	if r.cancelledByUser(runID, cancelSeen) {
		r.cancelRun(runID)
		return
	}
	r.wsLog(runID, fmt.Sprintf("payload ready: %d bytes read", bytesRead))

	// Encrypt the finished archive when requested. Encryption happens here,
	// on the customer machine, before anything leaves for storage.
	// The per-backup data key is generated fresh and sent to the server
	// (envelope-encrypted at rest) with the completion report.
	archivePath := payloadPath
	archiveChecksum := payloadChecksum
	dataKeyB64 := ""
	artifactName := fmt.Sprintf("%s_%s", job.Name, runID)
	if job.Encrypted {
		key, err := GenerateDataKey()
		if err != nil {
			r.failRun(runID, "generate data key failed", err)
			return
		}
		encPath := payloadPath + ".enc"
		checksum, err := EncryptFile(key, payloadPath, encPath)
		if err != nil {
			os.Remove(encPath)
			r.failRun(runID, "encrypt failed", err)
			return
		}
		defer os.Remove(encPath)
		archivePath = encPath
		archiveChecksum = checksum
		dataKeyB64 = base64.StdEncoding.EncodeToString(key)
		artifactName += ".enc"
		log.Printf("run %s: encrypted archive with fresh data key", runID)
	}

	// Upload through the storage provider. The object key (never a URL)
	// is what gets registered as the artifact's storage_path.
	key := storage.BuildKey(job.OrganizationID, job.JobID, runID, artifactName)
	payload, err := os.Open(archivePath)
	if err != nil {
		r.failRun(runID, "open payload failed", err)
		return
	}
	payloadStat, err := payload.Stat()
	if err != nil {
		payload.Close()
		r.failRun(runID, "stat payload failed", err)
		return
	}
	info, err := store.Put(ctx, key, payload, payloadStat.Size(), storage.PutOptions{
		ContentType: storage.ContentTypeForName(artifactName),
		Metadata: map[string]string{
			storage.MetaChecksumSHA256: archiveChecksum,
			storage.MetaRunID:          runID,
			storage.MetaArtifactName:   artifactName,
		},
	})
	payload.Close()
	if err != nil {
		// Local temp payloads are removed by the deferred cleanups above;
		// the next scheduled run retries the backup from scratch.
		r.failRun(runID, "upload failed", err)
		return
	}
	uploaded := info.Size
	r.wsLog(runID, fmt.Sprintf("uploaded %d bytes -> %s", uploaded, info.Location))

	// Verify before trusting: HEAD the object and compare size and the
	// VaultGuard SHA-256 metadata (S3 ETags are NOT content hashes for
	// multipart uploads). A mismatch deletes the remote object so a later
	// verify/reconcile never trusts it.
	head, err := store.Head(ctx, key)
	if err != nil {
		r.failRun(runID, "verify failed: HEAD", err)
		return
	}
	if head.Size != uploaded {
		_ = store.Delete(ctx, key)
		r.failRun(runID, fmt.Sprintf("verify failed: size mismatch (wrote %d, stored %d)", uploaded, head.Size), nil)
		return
	}
	if head.ChecksumSHA256 != "" && head.ChecksumSHA256 != strings.ToLower(archiveChecksum) {
		_ = store.Delete(ctx, key)
		r.failRun(runID, "verify failed: checksum mismatch", nil)
		return
	}
	dest := info.Location

	if _, err := r.client.RegisterArtifact(runID, artifactName, uploaded, archiveChecksum, dest); err != nil {
		log.Printf("run %s: register artifact: %v", runID, err)
	}

	// Walk the server state machine: RUNNING → UPLOADING → VERIFYING →
	// COMPLETED. The upload already happened locally above, so these are
	// quick successive transitions carrying the final counters.
	for _, status := range []string{"UPLOADING", "VERIFYING", "COMPLETED"} {
		cancel, err := r.reportWithRetry(ctx, runID, RunStatusUpdate{
			Status:          status,
			BytesRead:       bytesRead,
			BytesCompressed: bytesCompressed,
			BytesUploaded:   uploaded,
			StoragePath:     dest,
			Checksum:        archiveChecksum,
			DataKey:         dataKeyB64,
		})
		if err != nil {
			log.Printf("run %s: report %s: %v (payload is at %s)", runID, status, err, dest)
			var rejected *apiError
			if errors.As(err, &rejected) {
				// The server will never accept this run: end it now instead
				// of leaving it in flight, where it blocks the job.
				r.failRun(runID, "server rejected the completed backup", err)
			}
			return
		}
		if r.cancelledByUser(runID, cancel) {
			// Remove the just-uploaded object so a cancelled run leaves
			// no orphan behind (provider-aware: S3 key or local file).
			_ = store.Delete(ctx, key)
			r.cancelRun(runID)
			return
		}
	}
	log.Printf("run %s: COMPLETED %d bytes -> %s", runID, uploaded, dest)
	r.wsLog(runID, fmt.Sprintf("COMPLETED %d bytes", uploaded))
	if r.ws != nil {
		r.ws.forget(runID)
	}
}

// Retry schedule for final status reports. Variables for tests.
var (
	reportRetryFirst = 2 * time.Second
	reportRetryMax   = time.Minute
	reportRetryFor   = 30 * time.Minute
)

// reportWithRetry sends a status report, riding out network failures and
// server restarts: the backup is already stored, so losing it to one failed
// request would be a waste. Repeating a report is safe because the server
// treats a same-status report as a no-op. Permanent rejections return at once.
func (r *Runner) reportWithRetry(ctx context.Context, runID string, u RunStatusUpdate) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, reportRetryFor)
	defer cancel()
	for delay := reportRetryFirst; ; delay = min(delay*2, reportRetryMax) {
		cancelled, err := r.client.UpdateRunStatus(runID, u)
		if err == nil || !retryable(err) {
			return cancelled, err
		}
		log.Printf("run %s: report %s: %v, retrying in %s", runID, u.Status, err, delay)
		select {
		case <-ctx.Done():
			// Deliberately not an apiError: the server never ruled on this
			// run, so its stale-run check finalizes it.
			return false, fmt.Errorf("gave up reporting: %s", err)
		case <-time.After(delay):
		}
	}
}

// retryable reports whether a failed request may succeed later: transport
// errors, server-side errors, throttling, and lost update races.
func retryable(err error) bool {
	var rejected *apiError
	if !errors.As(err, &rejected) {
		return true
	}
	return rejected.code >= 500 || rejected.code == http.StatusConflict ||
		rejected.code == http.StatusTooManyRequests || rejected.code == http.StatusRequestTimeout
}

func (r *Runner) produceBackupPayload(
	ctx context.Context,
	runID string,
	job *JobConfig,
	progress func(read, total int64),
) (payloadPath string, bytesRead, bytesCompressed int64, payloadChecksum string, ok bool) {
	switch job.SourceType {
	case "FILESYSTEM":
		res, err := BackupFilesystem(job.SourcePath, job.Mode, splitPatterns(job.IncludePatterns), splitPatterns(job.ExcludePatterns), progress)
		if err != nil {
			r.failRun(runID, "backup failed", err)
			return "", 0, 0, "", false
		}
		return res.ArchivePath, res.BytesRead, res.BytesCompressed, res.Checksum, true

	case "POSTGRES":
		if job.SourceDatabase == "" {
			r.failRun(runID, "POSTGRES job has no source_database configured", nil)
			return "", 0, 0, "", false
		}
		dumpPath, size, err := BackupPostgres(ctx, pgFor(job, r.cfg.PG), job.SourceDatabase, strings.ToUpper(job.Mode) == "COMPRESSED")
		clearConnection(job)
		if err != nil {
			r.failRun(runID, "pg_dump failed", err)
			return "", 0, 0, "", false
		}
		checksum, err := ChecksumFile(dumpPath)
		if err != nil {
			os.Remove(dumpPath)
			r.failRun(runID, "checksum failed", err)
			return "", 0, 0, "", false
		}
		log.Printf("run %s: pg_dump %q -> %d bytes", runID, job.SourceDatabase, size)
		return dumpPath, size, size, checksum, true

	case "MONGODB":
		if job.SourceDatabase == "" {
			r.failRun(runID, "MONGODB job has no source_database configured", nil)
			return "", 0, 0, "", false
		}
		format := strings.ToUpper(strings.TrimSpace(job.ExportFormat))
		if format == "" {
			format = "ARCHIVE"
		}
		var outPath string
		var size int64
		var err error
		var label string
		mongoURI := mongoURIFor(job, r.cfg.MONGO.URI)
		switch format {
		case "ARCHIVE":
			label = "mongodump"
			outPath, size, err = BackupMongo(ctx, mongoURI, job.SourceDatabase)
		case "JSON":
			label = "mongo json export"
			outPath, size, err = ExportMongo(ctx, mongoURI, job.SourceDatabase, "JSON", strings.ToUpper(job.Mode) == "COMPRESSED")
		case "CSV":
			label = "mongo csv export"
			outPath, size, err = ExportMongo(ctx, mongoURI, job.SourceDatabase, "CSV", strings.ToUpper(job.Mode) == "COMPRESSED")
		default:
			r.failRun(runID, fmt.Sprintf("unknown export_format %q (want ARCHIVE, JSON, or CSV)", job.ExportFormat), nil)
			return "", 0, 0, "", false
		}
		clearConnection(job)
		if err != nil {
			r.failRun(runID, label+" failed", err)
			return "", 0, 0, "", false
		}
		checksum, err := ChecksumFile(outPath)
		if err != nil {
			os.Remove(outPath)
			r.failRun(runID, "checksum failed", err)
			return "", 0, 0, "", false
		}
		log.Printf("run %s: %s %q -> %d bytes", runID, label, job.SourceDatabase, size)
		r.wsLog(runID, fmt.Sprintf("%s %q -> %d bytes", label, job.SourceDatabase, size))
		return outPath, size, size, checksum, true

	default: // MSSQL
		if job.SourceDatabase == "" {
			r.failRun(runID, "MSSQL job has no source_database configured", nil)
			return "", 0, 0, "", false
		}
		bakPath, size, err := BackupMssql(ctx, mssqlFor(job, r.cfg.MSSQL), job.SourceDatabase, strings.ToUpper(job.Mode) == "COMPRESSED")
		clearConnection(job)
		if err != nil {
			r.failRun(runID, "BACKUP DATABASE failed", err)
			return "", 0, 0, "", false
		}
		checksum, err := ChecksumFile(bakPath)
		if err != nil {
			os.Remove(bakPath)
			r.failRun(runID, "checksum failed", err)
			return "", 0, 0, "", false
		}
		log.Printf("run %s: BACKUP DATABASE %q -> %d bytes", runID, job.SourceDatabase, size)
		return bakPath, size, size, checksum, true
	}
}
