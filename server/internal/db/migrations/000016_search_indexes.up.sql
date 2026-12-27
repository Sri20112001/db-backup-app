-- Search boxes match anywhere in the text (LOWER(col) LIKE '%term%'), which an
-- ordinary index cannot serve. Trigram indexes can, but need the pg_trgm
-- extension. It ships with PostgreSQL and any role with CREATE on the database
-- may install it (13+), yet some managed or stripped-down servers refuse it.
-- Search works without the indexes, only slower, so that is not worth refusing
-- to start: the migration then leaves a warning and moves on.
-- To add them later, install pg_trgm and run the statements below by hand.
--
-- PostgreSQL only. SQLite scans the organization's rows instead.
DO $$
BEGIN
  CREATE EXTENSION IF NOT EXISTS pg_trgm;

  CREATE INDEX IF NOT EXISTS idx_jobs_name_search ON backup_jobs USING gin (lower(name) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_jobs_source_path_search ON backup_jobs USING gin (lower(source_path) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_agents_name_search ON agents USING gin (lower(name) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_agents_machine_search ON agents USING gin (lower(machine_name) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_connections_name_search ON database_connections USING gin (lower(name) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_connections_host_search ON database_connections USING gin (lower(host) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_restores_destination_search ON restore_jobs USING gin (lower(destination_path) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_restores_database_search ON restore_jobs USING gin (lower(target_database) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_alerts_title_search ON alerts USING gin (lower(title) gin_trgm_ops);
  CREATE INDEX IF NOT EXISTS idx_alerts_message_search ON alerts USING gin (lower(message) gin_trgm_ops);
EXCEPTION
  -- No permission, or the extension is not available on this server.
  WHEN insufficient_privilege OR undefined_file OR feature_not_supported OR undefined_object THEN
    RAISE WARNING 'search indexes skipped, pg_trgm is unavailable: %', SQLERRM;
END $$;
