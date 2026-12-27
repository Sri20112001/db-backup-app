package services

import (
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

func offlineKey(agentID uuid.UUID) string { return "agent-offline:" + agentID.String() }

func (h *HealthMonitor) checkAgents() {
	var agents []models.Agent
	if err := h.db.Where("revoked_at IS NULL AND last_seen_at IS NOT NULL").Find(&agents).Error; err != nil {
		log.Warn().Err(err).Msg("agent check: list agents failed")
		return
	}

	// First, auto-resolve offline alerts for agents that came back (fresh
	// heartbeat and not revoked). The monitor's per-org threshold is the same
	// one used to mark them offline, so recovery uses the global floor — an
	// agent fresh within 3 min is alive under every org's configuration.
	firing := h.firingAlerts(models.AlertAgentOffline)
	var recovered []models.Alert
	for _, agent := range agents {
		if time.Since(*agent.LastSeenAt) <= 3*time.Minute {
			recovered = append(recovered, firing[offlineKey(agent.ID)]...)
		}
	}
	resolveFiring(h.db, recovered)

	// Then mark stale agents offline and raise their alerts. Per-org
	// threshold: an org that tightened its SLA gets faster alerts. Agents
	// already flagged offline are skipped, their alert is still open.
	thresholds := h.loadThresholds()
	var stale []models.Agent
	var ids []uuid.UUID
	var keys []string
	for _, agent := range agents {
		if agent.Status == models.AgentOffline ||
			time.Since(*agent.LastSeenAt) < thresholds.of(agent.OrganizationID).offlineAfter {
			continue
		}
		stale = append(stale, agent)
		ids = append(ids, agent.ID)
		keys = append(keys, offlineKey(agent.ID))
	}
	if len(stale) == 0 {
		return
	}
	if err := inChunks(ids, func(part []uuid.UUID) error {
		return h.db.Model(&models.Agent{}).Where("id IN ?", part).Update("status", models.AgentOffline).Error
	}); err != nil {
		log.Warn().Err(err).Msg("agent check: marking agents offline failed")
	}

	// Flap guard: a re-fire within 1h of the previous alert's creation stays
	// silent (the firing row itself still coalesces while open).
	recent := map[string]bool{}
	if err := inChunks(keys, func(part []string) error {
		var found []string
		err := h.db.Model(&models.Alert{}).
			Where("dedup_key IN ? AND created_at > ?", part, time.Now().Add(-time.Hour)).
			Distinct().Pluck("dedup_key", &found).Error
		for _, k := range found {
			recent[k] = true
		}
		return err
	}); err != nil {
		log.Warn().Err(err).Msg("agent check: recent alert lookup failed")
	}

	for _, agent := range stale {
		if recent[offlineKey(agent.ID)] {
			continue
		}
		agentID := agent.ID
		RaiseAlert(h.db, h.mailer, AlertInput{
			OrgID:        agent.OrganizationID,
			Type:         models.AlertAgentOffline,
			Title:        "Agent Offline",
			Message:      "Agent " + agent.Name + " stopped reporting",
			AgentID:      &agentID,
			DedupKey:     offlineKey(agent.ID),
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
