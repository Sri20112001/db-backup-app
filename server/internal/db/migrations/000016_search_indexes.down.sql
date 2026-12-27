-- pg_trgm itself stays: something else in the database may use it.
DROP INDEX IF EXISTS idx_alerts_message_search;
DROP INDEX IF EXISTS idx_alerts_title_search;
DROP INDEX IF EXISTS idx_restores_database_search;
DROP INDEX IF EXISTS idx_restores_destination_search;
DROP INDEX IF EXISTS idx_connections_host_search;
DROP INDEX IF EXISTS idx_connections_name_search;
DROP INDEX IF EXISTS idx_agents_machine_search;
DROP INDEX IF EXISTS idx_agents_name_search;
DROP INDEX IF EXISTS idx_jobs_source_path_search;
DROP INDEX IF EXISTS idx_jobs_name_search;
