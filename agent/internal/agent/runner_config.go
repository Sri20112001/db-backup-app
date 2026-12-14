package agent

import (
	"os"
	"strings"

	"github.com/backup-saas/agent/internal/storage"
)

// pgForConn resolves PostgreSQL credentials from a saved connection, falling
// back to env config for fields left blank.
func pgForConn(conn *ConnectionConfig, fallback PgConfig) PgConfig {
	// A saved connection always wins when present — including no-auth
	// endpoints (empty user/password); per-field fallbacks below cover
	// fields the connection leaves blank.
	if conn != nil {
		port := conn.Port
		if port == 0 {
			port = 5432
		}
		host := conn.Host
		if host == "" {
			host = fallback.Host
		}
		user := conn.Username
		if user == "" {
			user = fallback.User
		}
		return PgConfig{Host: host, Port: port, User: user, Password: conn.Password}
	}
	return fallback
}

func pgFor(job *JobConfig, fallback PgConfig) PgConfig {
	if job == nil {
		return fallback
	}
	return pgForConn(job.Connection, fallback)
}

func mongoURIForConn(conn *ConnectionConfig, fallback string) string {
	// Saved connection wins when present; empty user means no-auth URI.
	if conn != nil {
		host := conn.Host
		if host == "" {
			host = "localhost"
		}
		port := conn.Port
		if port == 0 {
			port = 27017
		}
		return buildMongoURI(conn.Username, conn.Password, host, port)
	}
	return fallback
}

func mongoURIFor(job *JobConfig, fallback string) string {
	if job == nil {
		return fallback
	}
	return mongoURIForConn(job.Connection, fallback)
}

func mssqlForConn(conn *ConnectionConfig, fallback MssqlConfig) MssqlConfig {
	// Saved connection wins when present — including Windows integrated auth
	// (empty user/password); per-field fallbacks below cover blank fields.
	if conn != nil {
		host := conn.Host
		if host == "" {
			host = fallback.Server
		} else if conn.Port != 0 && conn.Port != 1433 {
			host = strings.Join([]string{host, itoa(conn.Port)}, ",")
		}
		user := conn.Username
		pw := conn.Password
		if user == "" {
			user = fallback.User
			pw = fallback.Password
		}
		return MssqlConfig{Server: host, User: user, Password: pw, BackupDir: fallback.BackupDir}
	}
	return fallback
}

func mssqlFor(job *JobConfig, fallback MssqlConfig) MssqlConfig {
	if job == nil {
		return fallback
	}
	return mssqlForConn(job.Connection, fallback)
}

func buildMongoURI(user, password, host string, port int) string {
	if user == "" {
		return strings.Join([]string{"mongodb://", host, ":", itoa(port), "/?authSource=admin"}, "")
	}
	return strings.Join([]string{"mongodb://", escapeUser(user), ":", escapeUser(password), "@", host, ":", itoa(port), "/?authSource=admin"}, "")
}

func escapeUser(s string) string {
	r := strings.ReplaceAll(s, "%", "%25")
	r = strings.ReplaceAll(r, "@", "%40")
	r = strings.ReplaceAll(r, "/", "%2F")
	r = strings.ReplaceAll(r, ":", "%3A")
	return r
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	pos := len(b)
	for n > 0 {
		pos--
		b[pos] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}

func clearConnection(job *JobConfig) {
	if job.Connection != nil {
		// Best-effort memory hygiene: drop the secret as soon as the backup
		// payload is produced (upload uses storage creds, not DB creds).
		job.Connection.Password = ""
	}
}

func clearRestoreConnection(rs *Restore) {
	if rs.Connection != nil {
		rs.Connection.Password = ""
	}
}

func s3ConfigFrom(st StorageConfig) *storage.S3Config {
	if !strings.EqualFold(strings.TrimSpace(st.Type), "S3") {
		return nil
	}
	return &storage.S3Config{
		Bucket:       st.Bucket,
		Region:       st.Region,
		Endpoint:     st.Endpoint,
		UsePathStyle: st.UsePathStyle,
		AccessKey:    st.AccessKey,
		SecretKey:    st.SecretKey,
	}
}

// storageForJob resolves the provider for a claimed job. It prefers the
// self-contained Storage block new servers send; older servers only send
// the flat Storage* fields, which map to the same config.
func storageForJob(job *JobConfig) (storage.Storage, error) {
	st := job.Storage
	if strings.TrimSpace(st.Type) == "" {
		st = StorageConfig{
			Type:     job.StorageType,
			Path:     job.StoragePath,
			Bucket:   job.StorageBucket,
			Region:   job.StorageRegion,
			Endpoint: job.StorageEndpoint,
		}
	}
	return storage.ForJob(st.Type, st.Path, s3ConfigFrom(st))
}

// storageForRestore resolves the provider for a claimed restore, with the
// same old-server fallback as backups.
func storageForRestore(rs *Restore) (storage.Storage, error) {
	st := rs.Storage
	if strings.TrimSpace(st.Type) == "" {
		st = StorageConfig{
			Type: rs.StorageType,
		}
	}
	// LOCAL restores read artifact files in place; the root only matters
	// for key-style paths, which legacy absolute paths bypass anyway.
	root := st.Path
	s3cfg := s3ConfigFrom(st)
	if s3cfg != nil {
		root = ""
	} else if root == "" {
		// Restores address artifacts by their registered absolute path;
		// any existing directory root works for validation purposes.
		root = os.TempDir()
	}
	return storage.ForJob(st.Type, root, s3cfg)
}
