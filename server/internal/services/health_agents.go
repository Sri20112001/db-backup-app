package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/rs/zerolog/log"
)

func (h *HealthMonitor) checkAgents() {
	// First, auto-resolve offline alerts for agents that came back (fresh
	// heartbeat and not revoked). The monitor's per-org threshold is the same
	// one used to mark them offline, so recovery uses the global floor — an
	// agent fresh within 3 min is alive under every org's configuration.
	recoverCutoff := time.Now().Add(-3 * time.Minute)
	var alive []models.Agent
	h.db.Where("revoked_at IS NULL AND last_seen_at >= ?", recoverCutoff).Find(&alive)
	for _, agent := range alive {
		ResolveAlerts(h.db, agent.OrganizationID, models.AlertAgentOffline,
			"agent-offline:"+agent.ID.String())
	}

	// Then mark stale agents offline and raise (or coalesce) their alerts.
	// Per-org threshold: an org that tightened its SLA gets faster alerts.
	var agents []models.Agent
	h.db.Where("revoked_at IS NULL AND last_seen_at IS NOT NULL").Find(&agents)

	for _, agent := range agents {
		th := h.loadThresholds(agent.OrganizationID)
		if agent.LastSeenAt != nil && time.Since(*agent.LastSeenAt) < th.offlineAfter {
			continue
		}
		if agent.Status == models.AgentOffline {
			continue // already flagged; the firing alert coalesces below
		}
		h.db.Model(&agent).Update("status", models.AgentOffline)
		agentID := agent.ID
		dedupKey := "agent-offline:" + agent.ID.String()
		// Flap guard: a re-fire within 1h of the previous alert's creation
		// stays silent (the firing row itself still coalesces while open).
		var recent int64
		h.db.Model(&models.Alert{}).
			Where("dedup_key = ? AND created_at > ?", dedupKey, time.Now().Add(-time.Hour)).
			Count(&recent)
		if recent > 0 {
			continue
		}
		RaiseAlert(h.db, h.mailer, AlertInput{
			OrgID:        agent.OrganizationID,
			Type:         models.AlertAgentOffline,
			Title:        "Agent Offline",
			Message:      "Agent " + agent.Name + " stopped reporting",
			AgentID:      &agentID,
			DedupKey:     dedupKey,
			EmailSubject: "[VaultGuard] Agent Offline: " + agent.Name,
			EmailBody:    "Agent " + agent.Name + " stopped reporting.\n\nScheduled backups for its jobs will be missed until it reconnects.",
		})
		realtime.Publish(realtime.DefaultHub, agent.OrganizationID.String(), realtime.Event{
			Type:    realtime.TypePresence,
			Payload: map[string]interface{}{"id": agent.ID.String(), "name": agent.Name, "status": string(models.AgentOffline)},
		})
		log.Warn().Str("agent_id", agent.ID.String()).Msg("agent marked offline")
	}
}
