// Regression tests for the dashboard edit flows: what the edit form sends
// must be what the server stores. DB-gated via testutil.OpenDB.
package handlers_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/google/uuid"
)

func (f *policyFixture) loadJob(t *testing.T, id string) models.BackupJob {
	t.Helper()
	var job models.BackupJob
	if err := f.db.Preload("Schedule").Where("id = ?", id).First(&job).Error; err != nil {
		t.Fatalf("load job: %v", err)
	}
	return job
}

func (f *policyFixture) addStorage(t *testing.T, orgID uuid.UUID) models.StorageTarget {
	t.Helper()
	s := models.StorageTarget{
		Base: models.Base{ID: uuid.New()}, OrganizationID: orgID,
		Name: "second-" + uuid.New().String()[:8], Type: models.StorageLocal, Path: t.TempDir(),
	}
	if err := f.db.Create(&s).Error; err != nil {
		t.Fatalf("create storage: %v", err)
	}
	t.Cleanup(func() { f.db.Unscoped().Delete(&s) })
	return s
}

func TestJobUpdate_MovesAgentAndStorage(t *testing.T) {
	f := setupPolicyFixture(t, "Move Org", "move@test.com")
	jobID := f.createJob(t, nil)
	agent2 := testutil.CreateAgent(t, f.db, f.org.ID, "tok-"+uuid.New().String())
	storage2 := f.addStorage(t, f.org.ID)

	rec := f.updateJob(t, jobID, map[string]interface{}{
		"agent_id": agent2.ID.String(), "storage_target_id": storage2.ID.String(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["agent"].(map[string]interface{})["id"]; got != agent2.ID.String() {
		t.Errorf("response still describes the old agent: %v", got)
	}
	job := f.loadJob(t, jobID)
	if job.AgentID != agent2.ID || job.StorageTargetID != storage2.ID {
		t.Errorf("agent/storage not saved: %s %s", job.AgentID, job.StorageTargetID)
	}
}

func TestJobUpdate_RejectsForeignAgentAndStorage(t *testing.T) {
	f := setupPolicyFixture(t, "Mine Org", "mine@test.com")
	other := testutil.CreateOrg(t, f.db, "Other Org", f.owner.ID)
	agent := testutil.CreateAgent(t, f.db, other.ID, "tok-"+uuid.New().String())
	storage := f.addStorage(t, other.ID)
	jobID := f.createJob(t, nil)

	for field, id := range map[string]string{
		"agent_id": agent.ID.String(), "storage_target_id": storage.ID.String(),
	} {
		if rec := f.updateJob(t, jobID, map[string]interface{}{field: id}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s from another organization: got %d, want 400", field, rec.Code)
		}
	}
}

func TestJobUpdate_ScheduleSetClearSet(t *testing.T) {
	f := setupPolicyFixture(t, "Sched Org", "sched@test.com")
	jobID := f.createJob(t, map[string]interface{}{"cron_expr": "0 2 * * *", "timezone": "Asia/Kolkata"})

	// Omitted: unchanged.
	f.updateJob(t, jobID, nil)
	if s := f.loadJob(t, jobID).Schedule; s == nil || s.CronExpr != "0 2 * * *" || s.Timezone != "Asia/Kolkata" {
		t.Fatalf("omitting cron_expr changed the schedule: %+v", s)
	}
	// Empty: manual.
	f.updateJob(t, jobID, map[string]interface{}{"cron_expr": ""})
	if s := f.loadJob(t, jobID).Schedule; s != nil {
		t.Fatalf("schedule not removed: %+v", s)
	}
	// And back again: the unique index must not get in the way.
	if rec := f.updateJob(t, jobID, map[string]interface{}{"cron_expr": "30 4 * * *"}); rec.Code != http.StatusOK {
		t.Fatalf("re-schedule: %d %s", rec.Code, rec.Body.String())
	}
	if s := f.loadJob(t, jobID).Schedule; s == nil || s.CronExpr != "30 4 * * *" {
		t.Fatalf("schedule not restored: %+v", s)
	}
}

func TestJobSchedule_RejectsWhatTheSchedulerCannotRun(t *testing.T) {
	f := setupPolicyFixture(t, "Bad Cron Org", "badcron@test.com")
	jobID := f.createJob(t, map[string]interface{}{"cron_expr": "0 2 * * *"})
	for _, extra := range []map[string]interface{}{
		{"cron_expr": "99 99 * * *"},
		{"cron_expr": "0 3 * * *", "timezone": "Mars/Olympus"},
	} {
		if rec := f.updateJob(t, jobID, extra); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: got %d, want 400", extra, rec.Code)
		}
	}
	if s := f.loadJob(t, jobID).Schedule; s == nil || s.CronExpr != "0 2 * * *" {
		t.Errorf("rejected update changed the schedule: %+v", s)
	}
}

func TestJobUpdate_PolicyDetachAndOmittedFields(t *testing.T) {
	f := setupPolicyFixture(t, "Detach Org", "detach@test.com")
	rec := doReq(t, f.router, "POST", "/vaultguard/api/organizations/"+f.org.ID.String()+"/backup-policies",
		map[string]interface{}{"name": "P", "retention_days": 14}, userAuth(f.jwt))
	policyID := decodeBody(t, rec)["id"].(string)
	jobID := f.createJob(t, map[string]interface{}{
		"policy_id": policyID, "retention_days": 45, "rpo_target_minutes": 60,
	})

	f.updateJob(t, jobID, map[string]interface{}{"retention_days": 0})
	job := f.loadJob(t, jobID)
	if job.PolicyID == nil || job.RetentionDays != 45 || job.RPOTargetMinutes != 60 {
		t.Errorf("omitted fields were overwritten: policy=%v retention=%d rpo=%d", job.PolicyID, job.RetentionDays, job.RPOTargetMinutes)
	}
	f.updateJob(t, jobID, map[string]interface{}{"policy_id": ""})
	if job := f.loadJob(t, jobID); job.PolicyID != nil {
		t.Errorf("policy not detached")
	}
}

// Moving a job must not redirect restores of backups already taken.
func TestRestore_UsesStorageOfTheRunAfterJobMoves(t *testing.T) {
	f := setupPolicyFixture(t, "Pin Org", "pin@test.com")
	jobID := f.createJob(t, nil)
	run := f.createRun(t, jobID, models.RunCompleted, time.Minute)
	f.updateJob(t, jobID, map[string]interface{}{"storage_target_id": f.addStorage(t, f.org.ID).ID.String()})

	restore := models.RestoreJob{
		Base: models.Base{ID: uuid.New()}, OrganizationID: f.org.ID, BackupRunID: run.ID,
		AgentID: f.agent.ID, Status: models.RestorePending, DestinationPath: t.TempDir(),
	}
	if err := f.db.Create(&restore).Error; err != nil {
		t.Fatalf("create restore: %v", err)
	}
	t.Cleanup(func() { f.db.Unscoped().Delete(&restore) })

	rec := doReq(t, f.router, "POST", "/vaultguard/api/agent/restores/"+restore.ID.String()+"/claim",
		nil, agentAuth(f.agent.ID.String(), f.rawTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["storage"].(map[string]interface{})["path"]; got != f.storage.Path {
		t.Errorf("restore reads from %v, want %s", got, f.storage.Path)
	}
}

func TestJobList_CountsJobsWhoseLatestRunFailed(t *testing.T) {
	f := setupPolicyFixture(t, "Fail Org", "fail@test.com")
	recovered, broken := f.createJob(t, nil), f.createJob(t, nil)
	f.createJob(t, nil) // never ran
	f.createRun(t, recovered, models.RunFailed, time.Minute)
	f.createRun(t, recovered, models.RunCompleted, 0)
	f.createRun(t, broken, models.RunCompleted, time.Minute)
	f.createRun(t, broken, models.RunFailed, 0)

	rec := doReq(t, f.router, "GET", "/vaultguard/api/organizations/"+f.org.ID.String()+"/backup-jobs", nil, userAuth(f.jwt))
	counts := decodeBody(t, rec)["counts"].(map[string]interface{})
	if counts["failed"].(float64) != 1 {
		t.Errorf("failed = %v, want 1", counts["failed"])
	}
}

func TestChangePassword_WrongCurrentIsNotAnExpiredSession(t *testing.T) {
	f := setupEnrollFixture(t, "Pwd Org", "pwd@test.com")
	rec := doReq(t, f.router, "POST", "/vaultguard/api/auth/change-password",
		map[string]interface{}{"current_password": "definitely-wrong", "new_password": "new-password-1"}, userAuth(f.jwt))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestEnroll_KeepsTypedNameAndReplacesPlaceholder(t *testing.T) {
	f := setupEnrollFixture(t, "Name Org", "name@test.com")
	raw, agentID := mintToken(t, f) // named "test-pc"
	if rec := doReq(t, f.router, "POST", "/vaultguard/api/agents/enroll", enrollBody(raw), nil); rec.Code != http.StatusOK {
		t.Fatalf("enroll: %d %s", rec.Code, rec.Body.String())
	}
	var agent models.Agent
	f.db.Where("id = ?", agentID).First(&agent)
	var machine models.Machine
	f.db.Where("agent_id = ?", agentID).First(&machine)
	if agent.Name != "test-pc" || machine.Hostname != "TEST-PC" {
		t.Errorf("agent=%q machine=%q", agent.Name, machine.Hostname)
	}

	raw, agentID = mintToken(t, f)
	f.db.Model(&models.Agent{}).Where("id = ?", agentID).Update("name", "pending-0a1b2c3d")
	doReq(t, f.router, "POST", "/vaultguard/api/agents/enroll", enrollBody(raw), nil)
	var auto models.Agent
	f.db.Where("id = ?", agentID).First(&auto)
	if auto.Name != "TEST-PC" {
		t.Errorf("placeholder kept: %q", auto.Name)
	}
}

// History must name the agent that ran the backup, also after the job moved.
func TestRunList_NamesTheAgentThatRan(t *testing.T) {
	f := setupPolicyFixture(t, "Ran Org", "ran@test.com")
	jobID := f.createJob(t, nil)
	f.createRun(t, jobID, models.RunCompleted, 0)
	other := testutil.CreateAgent(t, f.db, f.org.ID, "tok-"+uuid.New().String())
	f.db.Model(&other).Update("name", "somewhere-else")
	f.updateJob(t, jobID, map[string]interface{}{"agent_id": other.ID.String()})

	rec := doReq(t, f.router, "GET", "/vaultguard/api/organizations/"+f.org.ID.String()+"/backup-runs", nil, userAuth(f.jwt))
	run := decodeBody(t, rec)["data"].([]interface{})[0].(map[string]interface{})
	if run["agent_name"] != f.agent.Name {
		t.Errorf("agent_name = %v, want %q", run["agent_name"], f.agent.Name)
	}
}

// A job whose only run failed must not hide behind "unknown".
func TestHealth_NeverSucceededIsFailed(t *testing.T) {
	f := setupPolicyFixture(t, "Health Org", "health-failed@test.com")
	failed, idle := f.createJob(t, nil), f.createJob(t, nil)
	f.createRun(t, failed, models.RunFailed, 0)

	rec := doReq(t, f.router, "GET", "/vaultguard/api/organizations/"+f.org.ID.String()+"/dashboard/health", nil, userAuth(f.jwt))
	var jobs []struct {
		JobID  string `json:"job_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &jobs); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, j := range jobs {
		got[j.JobID] = j.Status
	}
	if got[failed] != "FAILED" || got[idle] != "UNKNOWN" {
		t.Errorf("failed-only = %q, never-run = %q", got[failed], got[idle])
	}
}
