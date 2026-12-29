package handlers

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/dbinspect"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/netguard"
	"github.com/gin-gonic/gin"
)

// Test verifies reachability with the stored encrypted credentials and
// refreshes the cached database details (sizes, table counts) best-effort.
// The password is decrypted in memory only, never logged or returned.
func (h *ConnectionHandler) Test(c *gin.Context) {
	conn, ok := h.loadOwned(c)
	if !ok {
		return
	}
	if !refuseInternalHost(c, conn.Host) {
		return
	}
	password, err := decrypt(h.encKey, conn.EncryptedPassword)
	if err != nil {
		h.markStatus(conn, models.ConnectionError)
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "error": "stored credential is unusable; re-enter the password"})
		return
	}
	// Empty password is legitimate (no-auth MongoDB, Windows integrated
	// auth) — the live connection attempt below is the real validation.
	start := time.Now()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()

	meta, testErr := dbinspect.CollectDatabases(ctx, conn.Type, conn.Host, conn.Port, conn.Username, password)
	if testErr != nil && conn.Type != models.ConnectionPostgres {
		// The server rarely shares the customer's LAN: fall back to TCP
		// reachability for non-Postgres engines (full auth is validated
		// agent-side via the loopback helper before save).
		if terr := testTCP(ctx, conn.Host, conn.Port); terr == nil {
			testErr = nil
			meta = conn.MetadataList()
		} else {
			testErr = terr
		}
	}
	if testErr != nil {
		h.markStatus(conn, models.ConnectionError)
		c.JSON(http.StatusBadGateway, gin.H{"status": "error", "error": dbinspect.Sanitize(testErr)})
		return
	}
	names := make([]string, 0, len(meta))
	for _, d := range meta {
		names = append(names, d.Name)
	}
	updates := map[string]interface{}{
		"status":            string(models.ConnectionConnected),
		"last_checked_at":   time.Now(),
		"database_names":    strings.Join(names, "\n"),
		"database_metadata": models.MarshalDatabaseMetadata(meta),
	}
	h.db.Model(conn).Updates(updates)
	h.db.Preload("Agent").First(conn, conn.ID)
	c.JSON(http.StatusOK, gin.H{
		"status":       "ok",
		"latency_ms":   time.Since(start).Milliseconds(),
		"databases":    conn.MetadataList(),
		"agent_status": string(conn.Agent.Status),
	})
}

// Databases returns cached database details for the job wizard and detail
// views, refreshing live when reachable. Never includes credentials.
func (h *ConnectionHandler) Databases(c *gin.Context) {
	conn, ok := h.loadOwned(c)
	if !ok {
		return
	}
	if !refuseInternalHost(c, conn.Host) {
		return
	}
	if password, err := decrypt(h.encKey, conn.EncryptedPassword); err == nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		if live, err := dbinspect.CollectDatabases(ctx, conn.Type, conn.Host, conn.Port, conn.Username, password); err == nil && len(live) > 0 {
			names := make([]string, 0, len(live))
			for _, d := range live {
				names = append(names, d.Name)
			}
			h.db.Model(conn).Updates(map[string]interface{}{
				"database_names":    strings.Join(names, "\n"),
				"database_metadata": models.MarshalDatabaseMetadata(live),
				"status":            string(models.ConnectionConnected),
				"last_checked_at":   time.Now(),
			})
			c.JSON(http.StatusOK, gin.H{"databases": live, "cached": false, "agent_status": string(conn.Agent.Status)})
			return
		}
	}
	cached := conn.MetadataList()
	c.JSON(http.StatusOK, gin.H{"databases": cached, "cached": true, "agent_status": string(conn.Agent.Status)})
}

// Tables drills into one database (tables/collections with row estimates)
// using the stored credential. Live query, never cached, never secrets.
func (h *ConnectionHandler) Tables(c *gin.Context) {
	conn, ok := h.loadOwned(c)
	if !ok {
		return
	}
	if !refuseInternalHost(c, conn.Host) {
		return
	}
	dbName := strings.TrimSpace(c.Param("dbname"))
	if dbName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "database name is required"})
		return
	}
	// Guard against cross-database probing outside the discovered list.
	known := false
	for _, d := range conn.MetadataList() {
		if d.Name == dbName {
			known = true
			break
		}
	}
	if !known {
		for _, d := range conn.DatabaseList() {
			if d == dbName {
				known = true
				break
			}
		}
	}
	if !known {
		c.JSON(http.StatusNotFound, gin.H{"error": "database not found on this connection"})
		return
	}
	password, err := decrypt(h.encKey, conn.EncryptedPassword)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stored credential is unusable; re-enter the password"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	tables, err := dbinspect.ListTables(ctx, conn.Type, conn.Host, conn.Port, conn.Username, password, dbName)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": dbinspect.Sanitize(err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"database": dbName, "tables": tables})
}

func (h *ConnectionHandler) markStatus(conn *models.DatabaseConnection, st models.ConnectionStatus) {
	now := time.Now()
	h.db.Model(conn).Updates(map[string]interface{}{"status": string(st), "last_checked_at": &now})
}

// refuseInternalHost stops connection tests from probing internal networks
// from the server. It writes the error response and returns false when refused.
func refuseInternalHost(c *gin.Context, host string) bool {
	if _, err := netguard.Check(c.Request.Context(), host); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "error": "host is not allowed: " + err.Error()})
		return false
	}
	return true
}

func testTCP(ctx context.Context, host string, port int) error {
	d := net.Dialer{Timeout: 10 * time.Second}
	if _, err := netguard.Check(ctx, host); err != nil {
		return err
	}
	nc, err := d.DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		return err
	}
	nc.Close()
	return nil
}
