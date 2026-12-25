package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// scriptedServer records statuses and heartbeats, and lets a test reject
// chosen status reports.
type scriptedServer struct {
	mu         sync.Mutex
	statuses   []string
	heartbeats []string
	// reply returns the HTTP code for the nth (1-based) report of status.
	reply func(status string, n int) int
	seen  map[string]int
}

func (s *scriptedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/agent/heartbeat" {
		id, _ := body["active_run_id"].(string)
		s.heartbeats = append(s.heartbeats, id)
	}
	if status, _ := body["status"].(string); status != "" {
		if s.seen == nil {
			s.seen = map[string]int{}
		}
		s.seen[status]++
		if s.reply != nil {
			if code := s.reply(status, s.seen[status]); code != http.StatusOK {
				w.WriteHeader(code)
				fmt.Fprint(w, `{"error":"scripted"}`)
				return
			}
		}
		s.statuses = append(s.statuses, status)
	}
	fmt.Fprint(w, "{}")
}

func runFilesystemBackup(t *testing.T, srv *scriptedServer) {
	t.Helper()
	first, limit := reportRetryFirst, reportRetryMax
	reportRetryFirst, reportRetryMax = time.Millisecond, time.Millisecond
	t.Cleanup(func() { reportRetryFirst, reportRetryMax = first, limit })

	api := httptest.NewServer(srv)
	defer api.Close()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Server: api.URL}, NewClient(api.URL, "token"), nil)
	r.executeBackup(context.Background(), "run-1", &JobConfig{
		JobID: "job-1", OrganizationID: "org-1", Name: "docs",
		SourceType: "FILESYSTEM", SourcePath: src, Mode: "NORMAL",
		StorageType: "LOCAL", Storage: StorageConfig{Type: "LOCAL", Path: t.TempDir()},
	})
	if id := r.activeRunID(); id != "" {
		t.Errorf("run %q still marked active after the backup ended", id)
	}
}

// A stored backup must not be lost to a brief server outage.
func TestFinalReportsRetryTemporaryFailures(t *testing.T) {
	srv := &scriptedServer{reply: func(status string, n int) int {
		if n <= 3 {
			return http.StatusBadGateway
		}
		return http.StatusOK
	}}
	runFilesystemBackup(t, srv)
	if want := []string{"UPLOADING", "VERIFYING", "COMPLETED"}; !slices.Equal(srv.statuses, want) {
		t.Errorf("statuses = %v, want %v", srv.statuses, want)
	}
}

// A permanent rejection must end the run, or it blocks every later backup.
func TestRejectedReportFailsRun(t *testing.T) {
	srv := &scriptedServer{reply: func(status string, n int) int {
		if status == "UPLOADING" {
			return http.StatusBadRequest
		}
		return http.StatusOK
	}}
	runFilesystemBackup(t, srv)
	if want := []string{"FAILED"}; !slices.Equal(srv.statuses, want) {
		t.Errorf("statuses = %v, want %v", srv.statuses, want)
	}
	if srv.seen["UPLOADING"] != 1 {
		t.Errorf("permanent rejection was retried %d times", srv.seen["UPLOADING"]-1)
	}
}

// Heartbeats must keep flowing, naming the run, while the poll loop is busy;
// a run past its timeout is no longer vouched for.
func TestHeartbeatNamesActiveRun(t *testing.T) {
	interval := heartbeatInterval
	heartbeatInterval = 5 * time.Millisecond

	srv := &scriptedServer{}
	api := httptest.NewServer(srv)
	defer api.Close()
	r := NewRunner(Config{Server: api.URL}, NewClient(api.URL, "token"), nil)

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.heartbeatLoop(ctx) }()
	defer func() { stop(); <-done; heartbeatInterval = interval }()

	waitFor := func(id string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.Lock()
			n := len(srv.heartbeats)
			ok := n > 0 && srv.heartbeats[n-1] == id
			srv.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("no heartbeat with active run %q", id)
	}
	jobCtx, expire := context.WithCancel(context.Background())
	r.setActive(jobCtx, "run-1")
	waitFor("run-1")
	expire()
	waitFor("")
}
