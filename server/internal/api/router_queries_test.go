package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/api"
	"github.com/backup-saas/server/internal/config"
	"github.com/backup-saas/server/internal/grpcserver"
	"github.com/backup-saas/server/internal/middleware"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type server struct {
	t     *testing.T
	db    *gorm.DB
	http  http.Handler
	org   models.Organization
	agent models.Agent
	token string
}

func newServer(t *testing.T, database *gorm.DB) *server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard
	user := testutil.CreateUser(t, database, "api@test.com", "password123")
	s := &server{t: t, db: database}
	s.org = testutil.CreateOrg(t, database, "API Org", user.ID)
	s.agent = testutil.CreateAgent(t, database, s.org.ID, "agent-token")
	cfg := &config.Config{JWTSecret: "test", JWTRefreshSecret: "test", EncryptionKeyBytes: make([]byte, 32)}
	s.http = api.NewRouter(database, cfg, grpcserver.NewServer(database, cfg.EncryptionKeyBytes, nil), nil)
	var err error
	if s.token, err = middleware.GenerateAccessToken(user.ID.String(), user.Email, "test", time.Hour); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *server) send(req *http.Request, wantStatus int, out any) {
	s.t.Helper()
	w := httptest.NewRecorder()
	s.http.ServeHTTP(w, req)
	if w.Code != wantStatus {
		s.t.Fatalf("%s %s: status %d, want %d: %s", req.Method, req.URL.Path, w.Code, wantStatus, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			s.t.Fatal(err)
		}
	}
}

// call makes a dashboard request inside the organization.
func (s *server) call(method, path, body string, wantStatus int, out any) {
	s.t.Helper()
	req := httptest.NewRequest(method, "/vaultguard/api/organizations/"+s.org.ID.String()+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.token)
	s.send(req, wantStatus, out)
}

func (s *server) create(row any) {
	s.t.Helper()
	if err := s.db.Create(row).Error; err != nil {
		s.t.Fatalf("seed %T: %v", row, err)
	}
}

// addJob seeds a job with one good run, one failed run, a baseline the good
// run deviates from, and a finished and a pending restore, each on its own
// storage target.
func (s *server) addJob(i int) models.BackupJob {
	target := models.StorageTarget{OrganizationID: s.org.ID, Name: fmt.Sprint("t", i), Type: models.StorageLocal, Path: fmt.Sprint("/store/", i)}
	s.create(&target)
	job := models.BackupJob{
		OrganizationID: s.org.ID, AgentID: s.agent.ID, StorageTargetID: target.ID, Name: fmt.Sprint("job-", i),
		SourceType: models.SourceFilesystem, Enabled: true, SLATargetMinutes: 1, RTOTargetMinutes: 1,
	}
	s.create(&job)
	done := time.Now().Add(-time.Hour)
	run := func(status models.BackupRunStatus, at time.Time) models.BackupRun {
		r := models.BackupRun{
			Base: models.Base{ID: uuid.New(), CreatedAt: at}, OrganizationID: s.org.ID, BackupJobID: job.ID, AgentID: s.agent.ID,
			StorageTargetID: target.ID, Status: status, CompletedAt: &at, DurationSeconds: 300, BytesUploaded: 1000,
		}
		s.create(&r)
		return r
	}
	run(models.RunFailed, done.Add(-time.Hour))
	good := run(models.RunCompleted, done)
	s.create(&models.BackupSizeBaseline{BackupJobID: job.ID, AvgBytes: 100, SampleCount: 5})
	s.create(&models.RestoreJob{OrganizationID: s.org.ID, BackupRunID: good.ID, AgentID: s.agent.ID, Status: models.RestoreCompleted, CompletedAt: &done, DurationSeconds: 30})
	s.create(&models.RestoreJob{OrganizationID: s.org.ID, BackupRunID: good.ID, AgentID: s.agent.ID, Status: models.RestorePending, DestinationPath: job.Name})
	return job
}

func TestEndpointsDoNotQueryPerRow(t *testing.T) {
	endpoints := map[string]func(s *server){
		"dashboard":     func(s *server) { s.call("GET", "/dashboard", "", 200, nil) },
		"backup health": func(s *server) { s.call("GET", "/dashboard/health", "", 200, nil) },
		"jobs":          func(s *server) { s.call("GET", "/backup-jobs", "", 200, nil) },
		"runs":          func(s *server) { s.call("GET", "/backup-runs", "", 200, nil) },
		"restores":      func(s *server) { s.call("GET", "/restores", "", 200, nil) },
		"agent restores": func(s *server) {
			req := httptest.NewRequest("GET", "/vaultguard/api/agent/restores", nil)
			req.Header.Set("Authorization", "Bearer agent-token")
			req.Header.Set("X-Agent-ID", s.agent.ID.String())
			var got []struct {
				Destination string `json:"destination_path"`
				Storage     struct{ Path string }
			}
			s.send(req, 200, &got)
			for _, r := range got {
				if want := strings.Replace(r.Destination, "job-", "/store/", 1); r.Storage.Path != want {
					s.t.Errorf("restore for %s got storage %q, want %q", r.Destination, r.Storage.Path, want)
				}
			}
		},
	}
	for name, call := range endpoints {
		t.Run(name, func(t *testing.T) {
			count := func(jobs int) int64 {
				s := newServer(t, testutil.OpenSQLite(t))
				for i := 0; i < jobs; i++ {
					s.addJob(i)
				}
				return testutil.CountQueries(t, s.db).During(func() { call(s) })
			}
			if small, large := count(3), count(12); small == 0 || large != small {
				t.Fatalf("3 jobs took %d queries, 12 jobs took %d", small, large)
			}
		})
	}
}

func TestDashboardNumbers(t *testing.T) {
	s := newServer(t, testutil.OpenSQLite(t))
	job := s.addJob(1)
	s.create(&models.BackupJob{OrganizationID: s.org.ID, AgentID: s.agent.ID, StorageTargetID: job.StorageTargetID, Name: "idle", SourceType: models.SourceFilesystem, Enabled: true})

	var overview struct {
		SLABreaches   int `json:"sla_breaches_24h"`
		SizeAnomalies []struct {
			JobName string `json:"job_name"`
			Pct     int    `json:"pct_change"`
		} `json:"size_anomalies"`
	}
	s.call("GET", "/dashboard", "", 200, &overview)
	if overview.SLABreaches != 1 || len(overview.SizeAnomalies) != 1 ||
		overview.SizeAnomalies[0].JobName != "job-1" || overview.SizeAnomalies[0].Pct != 900 {
		t.Errorf("overview = %+v", overview)
	}

	var health []struct {
		JobName        string `json:"job_name"`
		Status         string
		RecoveryPoints int        `json:"recovery_points"`
		LastFailureAt  *time.Time `json:"last_failure_at"`
		LastRestore    int        `json:"last_restore_seconds"`
		SLAStatus      string     `json:"sla_status"`
		RTOStatus      string     `json:"rto_status"`
		SizeAnomalyPct *int       `json:"size_anomaly_pct"`
	}
	s.call("GET", "/dashboard/health", "", 200, &health)
	if len(health) != 2 {
		t.Fatalf("got %d jobs", len(health))
	}
	for _, h := range health {
		if h.JobName == "idle" {
			if h.Status != "UNKNOWN" || h.RTOStatus != "NO_DATA" || h.RecoveryPoints != 0 || h.LastFailureAt != nil || h.SizeAnomalyPct != nil {
				t.Errorf("idle job = %+v", h)
			}
			continue
		}
		if h.Status != "HEALTHY" || h.RecoveryPoints != 1 || h.LastFailureAt == nil || h.LastRestore != 30 ||
			h.SLAStatus != "BREACH" || h.RTOStatus != "OK" || h.SizeAnomalyPct == nil || *h.SizeAnomalyPct != 900 {
			t.Errorf("active job = %+v", h)
		}
	}
}

// Cached lists must show a change on the very next read.
func TestCachedListsShowWritesImmediately(t *testing.T) {
	s := newServer(t, testutil.OpenSQLite(t))
	names := func(path string) string {
		var rows []struct{ Name string }
		s.call("GET", path, "", 200, &rows)
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}
	expect := func(path, want string) {
		t.Helper()
		if got := names(path); got != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	var created struct{ ID string }

	expect("/backup-policies", "")
	s.call("POST", "/backup-policies", `{"name":"nightly"}`, 201, &created)
	expect("/backup-policies", "nightly")
	s.call("PUT", "/backup-policies/"+created.ID, `{"name":"weekly"}`, 200, nil)
	expect("/backup-policies", "weekly")
	s.call("DELETE", "/backup-policies/"+created.ID, "", 204, nil)
	expect("/backup-policies", "")

	expect("/storage-targets", "")
	s.call("POST", "/storage-targets", `{"name":"disk","type":"LOCAL","path":"/b"}`, 201, &created)
	expect("/storage-targets", "disk")
	s.call("DELETE", "/storage-targets/"+created.ID, "", 204, nil)
	expect("/storage-targets", "")

	expect("/storage-regions", "")
	s.call("POST", "/storage-regions", `{"code":"lab","name":"Lab"}`, 201, nil)
	expect("/storage-regions", "Lab")
	// GORM drops the explicit false on insert, so the row is saved as a system
	// region, which cannot be deleted.
	s.db.Model(&models.S3Region{}).Where("code = ?", "lab").Update("is_system", false)
	s.call("DELETE", "/storage-regions/lab", "", 204, nil)
	expect("/storage-regions", "")

	var settings struct {
		URL string `json:"webhook_url"`
	}
	s.call("GET", "/notification-settings", "", 200, &settings)
	for _, url := range []string{"https://one.test", "https://two.test"} { // insert, then update
		s.call("PUT", "/notification-settings", `{"webhook_url":"`+url+`"}`, 200, nil)
		if s.call("GET", "/notification-settings", "", 200, &settings); settings.URL != url {
			t.Fatalf("webhook_url = %q, want %q", settings.URL, url)
		}
	}
}

func TestCachedListIsNotQueriedAgain(t *testing.T) {
	s := newServer(t, testutil.OpenSQLite(t))
	q := testutil.CountQueries(t, s.db)
	read := func() int64 { return q.During(func() { s.call("GET", "/storage-regions", "", 200, nil) }) }
	if first, second := read(), read(); second != first-1 {
		t.Fatalf("first read took %d queries, second %d", first, second)
	}
}

func TestBulkAlerts(t *testing.T) {
	databases := map[string]func(*testing.T) *gorm.DB{"sqlite": testutil.OpenSQLite, "postgres": testutil.OpenDB}
	for name, open := range databases {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, open(t))
			t.Cleanup(func() { s.db.Unscoped().Where("organization_id = ?", s.org.ID).Delete(&models.Alert{}) })
			add := func(org uuid.UUID, status models.AlertStatus) string {
				a := models.Alert{OrganizationID: org, Type: models.AlertBackupFailed, Title: "x", Status: status, Severity: models.SeverityWarning}
				s.create(&a)
				return a.ID.String()
			}
			firing, resolved, foreign := add(s.org.ID, models.AlertFiring), add(s.org.ID, models.AlertResolved), add(uuid.New(), models.AlertFiring)
			bulk := func(action string) map[string]models.Alert {
				var res struct{ Updated []models.Alert }
				s.call("POST", "/alerts/bulk", fmt.Sprintf(`{"action":%q,"ids":[%q,%q,%q]}`, action, firing, resolved, foreign), 200, &res)
				out := map[string]models.Alert{}
				for _, a := range res.Updated {
					out[a.ID.String()] = a
				}
				return out
			}

			got := bulk("ack")
			if a := got[firing]; len(got) != 1 || a.Status != models.AlertAcked || a.AcknowledgedBy == nil || a.Title != "x" {
				t.Errorf("ack updated %+v", got)
			}
			got = bulk("resolve")
			if a := got[firing]; len(got) != 1 || a.Status != models.AlertResolved || a.ResolvedAt == nil {
				t.Errorf("resolve updated %+v", got)
			}
			for i := 0; i < 2; i++ { // the second time they are already read
				if got = bulk("read"); len(got) != 2 || !got[firing].Read || !got[resolved].Read {
					t.Errorf("read updated %+v", got)
				}
			}
			var other models.Alert
			s.db.First(&other, "id = ?", foreign)
			if other.Status != models.AlertFiring || other.Read {
				t.Errorf("another organization's alert changed: %+v", other)
			}
			s.call("POST", "/alerts/bulk", `{"action":"delete","ids":["`+firing+`"]}`, 400, nil)
			s.call("POST", "/alerts/bulk", `{"action":"ack","ids":[]}`, 400, nil)
		})
	}
}
