-- Indexes for the columns the API filters and sorts by, plus the lookups the
-- dashboard, scheduler and health monitor run per job.
--
-- This file also runs on SQLite (the desktop app) at every start, see
-- sqliteIndexes in db.go. Keep it to CREATE INDEX IF NOT EXISTS statements
-- that both databases accept.
--
-- Every list is scoped to one organization and hides soft-deleted rows, so
-- the indexes lead with organization_id and skip deleted rows. A sort column
-- that is also a filter needs only one index.

-- Backup runs (the large table): GET /backup-runs, dashboard.
CREATE INDEX IF NOT EXISTS idx_runs_org_created ON backup_runs (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_runs_org_status_created ON backup_runs (organization_id, status, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_runs_org_started ON backup_runs (organization_id, started_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_runs_org_duration ON backup_runs (organization_id, duration_seconds) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_runs_org_uploaded ON backup_runs (organization_id, bytes_uploaded) WHERE deleted_at IS NULL;
-- One job's history in the list, and job-name search joined to runs.
CREATE INDEX IF NOT EXISTS idx_runs_org_job_created ON backup_runs (organization_id, backup_job_id, created_at) WHERE deleted_at IS NULL;
-- A job's newest run: scheduler retries, failed-jobs count on GET /backup-jobs.
CREATE INDEX IF NOT EXISTS idx_runs_job_created ON backup_runs (backup_job_id, created_at) WHERE deleted_at IS NULL;

-- GET /backup-jobs.
CREATE INDEX IF NOT EXISTS idx_jobs_org_created ON backup_jobs (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_org_updated ON backup_jobs (organization_id, updated_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_org_name ON backup_jobs (organization_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_org_enabled ON backup_jobs (organization_id, enabled) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_org_source ON backup_jobs (organization_id, source_type) WHERE deleted_at IS NULL;

-- GET /agents.
CREATE INDEX IF NOT EXISTS idx_agents_org_created ON agents (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_agents_org_name ON agents (organization_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_agents_org_last_seen ON agents (organization_id, last_seen_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_agents_org_status ON agents (organization_id, status) WHERE deleted_at IS NULL;

-- GET /connections (sorting by name uses idx_database_connections_org_name).
CREATE INDEX IF NOT EXISTS idx_connections_org_created ON database_connections (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_connections_org_updated ON database_connections (organization_id, updated_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_connections_org_status ON database_connections (organization_id, status) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_connections_org_type ON database_connections (organization_id, type) WHERE deleted_at IS NULL;

-- GET /restores.
CREATE INDEX IF NOT EXISTS idx_restores_org_created ON restore_jobs (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_restores_org_started ON restore_jobs (organization_id, started_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_restores_org_duration ON restore_jobs (organization_id, duration_seconds) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_restores_org_status ON restore_jobs (organization_id, status) WHERE deleted_at IS NULL;

-- GET /alerts.
CREATE INDEX IF NOT EXISTS idx_alerts_org_created ON alerts (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_occurred ON alerts (organization_id, last_occurred_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_title ON alerts (organization_id, title) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_type_created ON alerts (organization_id, type, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_status_created ON alerts (organization_id, status, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_severity_created ON alerts (organization_id, severity, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alerts_org_read_created ON alerts (organization_id, read, created_at) WHERE deleted_at IS NULL;
-- Offline-agent flap guard: any status, recent created_at.
CREATE INDEX IF NOT EXISTS idx_alerts_dedup_created ON alerts (dedup_key, created_at) WHERE deleted_at IS NULL;

-- Lists with a fixed order.
CREATE INDEX IF NOT EXISTS idx_policies_org_created ON backup_policies (organization_id, created_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_enrollment_tokens_org_created ON enrollment_tokens (organization_id, created_at) WHERE deleted_at IS NULL;
