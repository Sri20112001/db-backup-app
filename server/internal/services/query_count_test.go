package services

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// fleet seeds n agents, each with one job, in one organization of its own
// SQLite database.
type fleet struct {
	db     *gorm.DB
	user   models.User
	org    models.Organization
	agents []models.Agent
	jobs   []models.BackupJob
	target models.StorageTarget
}

func newFleet(t *testing.T, n int) *fleet {
	t.Helper()
	database := testutil.OpenSQLite(t)
	f := &fleet{db: database}
	f.user = testutil.CreateUser(t, database, "fleet@test.com", "password123")
	f.org = testutil.CreateOrg(t, database, "Fleet", f.user.ID)
	f.target = models.StorageTarget{OrganizationID: f.org.ID, Name: "local", Type: models.StorageLocal, Path: t.TempDir()}
	f.create(t, &f.target)
	now := time.Now()
	for i := 0; i < n; i++ {
		agent := models.Agent{OrganizationID: f.org.ID, Name: fmt.Sprint("agent-", i), Status: models.AgentOnline, LastSeenAt: &now}
		f.create(t, &agent)
		job := models.BackupJob{
			OrganizationID: f.org.ID, AgentID: agent.ID, StorageTargetID: f.target.ID,
			Name: fmt.Sprint("job-", i), SourceType: models.SourceFilesystem, Enabled: true, RetentionDays: 30,
		}
		f.create(t, &job)
		f.agents, f.jobs = append(f.agents, agent), append(f.jobs, job)
	}
	return f
}

func (f *fleet) create(t *testing.T, row any) {
	t.Helper()
	if err := f.db.Create(row).Error; err != nil {
		t.Fatalf("seed %T: %v", row, err)
	}
}

func (f *fleet) run(t *testing.T, job models.BackupJob, status models.BackupRunStatus, age time.Duration, bytes int64) models.BackupRun {
	t.Helper()
	done := time.Now().Add(-age)
	run := models.BackupRun{
		Base:           models.Base{ID: uuid.New(), CreatedAt: done, UpdatedAt: done},
		OrganizationID: f.org.ID, BackupJobID: job.ID, AgentID: job.AgentID, StorageTargetID: f.target.ID,
		Status: status, CompletedAt: &done, BytesUploaded: bytes,
		StoragePath: filepath.Join(f.target.Path, uuid.NewString()),
	}
	f.create(t, &run)
	return run
}

const day = 24 * time.Hour

// Each background pass must run the same number of queries for 12 jobs as for
// 3. A query per job, agent or run shows up here as a growing count.
func TestBackgroundPassesDoNotQueryPerRow(t *testing.T) {
	passes := []struct {
		name string
		seed func(t *testing.T, f *fleet)
		pass func(f *fleet)
	}{
		{"scheduler tick", func(t *testing.T, f *fleet) {
			policy := models.BackupPolicy{OrganizationID: f.org.ID, Name: "p", Enabled: true, CronExpr: "0 0 1 1 *", MaxRetries: 3, RetryDelaySeconds: 3600}
			f.create(t, &policy)
			f.db.Model(&models.BackupJob{}).Where("1 = 1").Update("policy_id", policy.ID)
			for _, j := range f.jobs {
				f.run(t, j, models.RunFailed, time.Minute, 0)
			}
		}, func(f *fleet) {
			s := NewScheduler(f.db, nil)
			s.lastTick = time.Now()
			s.tick(time.Now())
		}},
		{"agents all online", func(t *testing.T, f *fleet) {
			f.create(t, &models.NotificationSettings{OrganizationID: f.org.ID, OfflineThresholdMin: 5, MissedWindowMult: 2})
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).checkAgents() }},
		{"agents recovered", func(t *testing.T, f *fleet) {
			for _, a := range f.agents {
				RaiseAlert(f.db, nil, AlertInput{OrgID: f.org.ID, Type: models.AlertAgentOffline, Title: "x", DedupKey: offlineKey(a.ID)})
			}
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).checkAgents() }},
		{"backups on time", func(t *testing.T, f *fleet) {
			for _, j := range f.jobs {
				f.create(t, &models.BackupSchedule{BackupJobID: j.ID, CronExpr: "0 * * * *"})
				f.run(t, j, models.RunCompleted, time.Minute, 1)
			}
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).checkMissedBackups() }},
		{"backups still missed", func(t *testing.T, f *fleet) {
			for _, j := range f.jobs {
				f.create(t, &models.BackupSchedule{BackupJobID: j.ID, CronExpr: "0 * * * *"})
			}
			(&HealthMonitor{db: f.db}).checkMissedBackups() // raises the alerts
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).checkMissedBackups() }},
		{"retention", func(t *testing.T, f *fleet) {
			for _, j := range f.jobs {
				f.run(t, j, models.RunCompleted, time.Hour, 1)
				f.run(t, j, models.RunCompleted, 40*day, 1)
				f.run(t, j, models.RunFailed, 40*day, 1)
			}
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).enforceRetention() }},
		{"size baselines", func(t *testing.T, f *fleet) {
			for _, j := range f.jobs {
				for i := 1; i <= 3; i++ {
					f.run(t, j, models.RunCompleted, time.Duration(i)*time.Hour, 100)
				}
			}
		}, func(f *fleet) { (&HealthMonitor{db: f.db}).updateSizeBaselines() }},
	}
	for _, p := range passes {
		t.Run(p.name, func(t *testing.T) {
			count := func(n int) int64 {
				f := newFleet(t, n)
				p.seed(t, f)
				return testutil.CountQueries(t, f.db).During(func() { p.pass(f) })
			}
			small, large := count(3), count(12)
			if small == 0 || large != small {
				t.Fatalf("3 jobs took %d queries, 12 jobs took %d", small, large)
			}
		})
	}
}

// The recipients' email preferences come from one query, and still apply.
func TestNotifyAlertReadsPrefsOnce(t *testing.T) {
	count := func(members int) int64 {
		f := newFleet(t, 0)
		for i := 0; i < members; i++ {
			u := testutil.CreateUser(t, f.db, fmt.Sprintf("m%d@test.com", i), "password123")
			f.create(t, &models.OrganizationMember{OrganizationID: f.org.ID, UserID: u.ID, Role: models.RoleAdmin})
		}
		// Everyone opted out, so nothing is sent.
		f.db.Exec("INSERT INTO user_notification_prefs (user_id, email_enabled, min_severity) SELECT id, false, 'info' FROM users")
		m := NewMailer("127.0.0.1", 1, "", "", "from@test.com")
		return testutil.CountQueries(t, f.db).During(func() {
			NotifyAlert(f.db, m, f.org.ID, models.SeverityCritical, "s", "b")
		})
	}
	if small, large := count(2), count(9); large != small {
		t.Fatalf("2 members took %d queries, 9 took %d", small, large)
	}
}

func TestMissedBackupLifecycle(t *testing.T) {
	f := newFleet(t, 2)
	for _, j := range f.jobs {
		f.create(t, &models.BackupSchedule{BackupJobID: j.ID, CronExpr: "0 * * * *"})
	}
	h := &HealthMonitor{db: f.db}
	alert := func(j models.BackupJob) (a models.Alert) {
		f.db.Where("dedup_key = ?", "backup-missed:"+j.ID.String()).First(&a)
		return a
	}

	h.checkMissedBackups()
	h.checkMissedBackups()
	for _, j := range f.jobs {
		if a := alert(j); a.Status != models.AlertFiring || a.OccurrenceCount != 2 {
			t.Fatalf("%s: want one firing alert seen twice, got %s x%d", j.Name, a.Status, a.OccurrenceCount)
		}
	}

	// Only the job that caught up is resolved; the other keeps counting.
	f.run(t, f.jobs[0], models.RunCompleted, time.Minute, 1)
	h.checkMissedBackups()
	if a := alert(f.jobs[0]); a.Status != models.AlertResolved || a.ResolvedAt == nil {
		t.Errorf("caught-up job: alert is %s", a.Status)
	}
	if a := alert(f.jobs[1]); a.Status != models.AlertFiring || a.OccurrenceCount != 3 {
		t.Errorf("late job: got %s x%d, want firing x3", a.Status, a.OccurrenceCount)
	}
}

func TestAgentOfflineLifecycle(t *testing.T) {
	f := newFleet(t, 3)
	h := &HealthMonitor{db: f.db}
	seen := func(i int, ago time.Duration) {
		f.db.Model(&f.agents[i]).Updates(map[string]any{"last_seen_at": time.Now().Add(-ago), "status": models.AgentOnline})
	}
	open := func(i int) (n int64) {
		f.db.Model(&models.Alert{}).Where("dedup_key = ? AND status = ?", offlineKey(f.agents[i].ID), models.AlertFiring).Count(&n)
		return n
	}
	seen(0, 10*time.Minute)
	seen(1, 10*time.Minute)
	h.checkAgents()
	if open(0) != 1 || open(1) != 1 || open(2) != 0 {
		t.Fatalf("open alerts = %d %d %d, want 1 1 0", open(0), open(1), open(2))
	}
	var a models.Agent
	f.db.First(&a, "id = ?", f.agents[0].ID)
	if a.Status != models.AgentOffline {
		t.Errorf("stale agent status = %s", a.Status)
	}

	seen(0, 0) // back online
	h.checkAgents()
	if open(0) != 0 || open(1) != 1 {
		t.Fatalf("after recovery: open alerts = %d %d, want 0 1", open(0), open(1))
	}

	seen(0, 10*time.Minute) // flaps again within the hour: stays silent
	h.checkAgents()
	if open(0) != 0 {
		t.Error("flapping agent raised a second alert within an hour")
	}
}

// Jobs handled together must still be judged one by one: each keeps its own
// last recovery point and its own window.
func TestRetentionKeepsEachJobsRecoveryPoint(t *testing.T) {
	f := newFleet(t, 4)
	h := &HealthMonitor{db: f.db}
	exists := func(r models.BackupRun) bool {
		var n int64
		f.db.Model(&models.BackupRun{}).Where("id = ?", r.ID).Count(&n)
		return n == 1
	}
	corrupt := func(r models.BackupRun) {
		f.create(t, &models.BackupArtifact{BackupRunID: r.ID, Name: "a", VerificationStatus: models.ArtifactVerifyFail})
	}

	// Job 0: a fresh backup, so the old one goes, with its file and rows.
	f.run(t, f.jobs[0], models.RunCompleted, time.Hour, 1)
	gone := f.run(t, f.jobs[0], models.RunCompleted, 40*day, 1)
	if err := os.WriteFile(gone.StoragePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	art := models.BackupArtifact{BackupRunID: gone.ID, Name: "a", StoragePath: gone.StoragePath}
	f.create(t, &art)
	f.create(t, &models.BackupChunk{ArtifactID: art.ID, Index: 0})
	// Job 1: only old backups. The newest stays.
	last := f.run(t, f.jobs[1], models.RunCompleted, 40*day, 1)
	older := f.run(t, f.jobs[1], models.RunCompleted, 50*day, 1)
	// Job 2: the newest backup is corrupt. The last good one stays.
	corrupt(f.run(t, f.jobs[2], models.RunCompleted, time.Hour, 1))
	good := f.run(t, f.jobs[2], models.RunCompleted, 40*day, 1)
	// Job 3: a longer window of its own.
	f.db.Model(&f.jobs[3]).Update("retention_days", 90)
	f.run(t, f.jobs[3], models.RunCompleted, time.Hour, 1)
	inWindow := f.run(t, f.jobs[3], models.RunCompleted, 40*day, 1)

	h.enforceRetention()

	if exists(gone) {
		t.Error("expired run was kept")
	}
	if _, err := os.Stat(gone.StoragePath); !os.IsNotExist(err) {
		t.Error("expired run's file was kept")
	}
	var left int64
	f.db.Model(&models.BackupChunk{}).Where("artifact_id = ?", art.ID).Count(&left)
	if left != 0 {
		t.Error("expired run's chunks were kept")
	}
	if !exists(last) || exists(older) {
		t.Errorf("only old backups: newest kept=%v, older kept=%v", exists(last), exists(older))
	}
	if !exists(good) {
		t.Error("last good backup was deleted in favor of a corrupt one")
	}
	if !exists(inWindow) {
		t.Error("run was deleted before its own job's window ended")
	}
}

func TestSizeBaselineUsesLastTenRuns(t *testing.T) {
	f := newFleet(t, 2)
	h := &HealthMonitor{db: f.db}
	for i := 0; i < 12; i++ {
		size := int64(100)
		if i >= 10 {
			size = 1_000_000 // older than the last ten: must not count
		}
		f.run(t, f.jobs[0], models.RunCompleted, time.Duration(i+1)*time.Hour, size)
	}
	f.run(t, f.jobs[1], models.RunCompleted, time.Hour, 100) // too few

	h.updateSizeBaselines()
	h.updateSizeBaselines() // the second pass updates in place
	var got []models.BackupSizeBaseline
	f.db.Find(&got)
	if len(got) != 1 || got[0].BackupJobID != f.jobs[0].ID || got[0].AvgBytes != 100 || got[0].SampleCount != 10 {
		t.Fatalf("baselines = %+v", got)
	}
}
