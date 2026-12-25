package services

import (
	"testing"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/google/uuid"
)

// A claimed run is judged by its own silence, not by whether the agent is
// online: an agent that restarted mid-backup is online but has forgotten it.
func TestStaleRuns(t *testing.T) {
	cases := []struct {
		name         string
		silent       time.Duration
		agentSeen    time.Duration
		cancel       bool
		wantStatus   models.BackupRunStatus
		wantCategory string
	}{
		{"agent back online, run forgotten", 16 * time.Minute, 10 * time.Second, false, models.RunFailed, "INTERRUPTED"},
		{"agent gone", 16 * time.Minute, 16 * time.Minute, false, models.RunFailed, "AGENT_OFFLINE"},
		{"cancelled then forgotten", 16 * time.Minute, 10 * time.Second, true, models.RunCancelled, "INTERRUPTED"},
		{"recently touched", 5 * time.Minute, 16 * time.Minute, false, models.RunRunning, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, job, _ := retentionFixture(t)
			started := time.Now().Add(-time.Hour)
			run := models.BackupRun{
				Base: models.Base{ID: uuid.New()}, OrganizationID: job.OrganizationID,
				BackupJobID: job.ID, AgentID: job.AgentID, StorageTargetID: job.StorageTargetID,
				Status: models.RunRunning, StartedAt: &started, CancelRequested: tc.cancel,
			}
			if err := h.db.Create(&run).Error; err != nil {
				t.Fatalf("seed run: %v", err)
			}
			h.db.Model(&run).UpdateColumn("updated_at", time.Now().Add(-tc.silent))
			h.db.Model(&models.Agent{}).Where("id = ?", job.AgentID).
				Update("last_seen_at", time.Now().Add(-tc.agentSeen))

			h.checkStaleRuns()

			var got models.BackupRun
			h.db.First(&got, "id = ?", run.ID)
			if got.Status != tc.wantStatus || got.FailureCategory != tc.wantCategory {
				t.Errorf("got %s/%q, want %s/%q", got.Status, got.FailureCategory, tc.wantStatus, tc.wantCategory)
			}
		})
	}
}
