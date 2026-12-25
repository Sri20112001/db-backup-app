package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// heartbeatInterval keeps a busy agent well inside the server's 3-minute
// offline and 15-minute abandoned-run thresholds. Variable for tests.
var heartbeatInterval = time.Minute

// Runner executes one piece of work at a time, polling the server.
type Runner struct {
	cfg     Config
	client  *Client
	ws      *WSClient
	revoked bool

	// activeRun is the backup being executed. The heartbeat goroutine reads
	// it while the poll loop is busy inside executeBackup.
	mu        sync.Mutex
	activeRun string
	activeCtx context.Context
}

// setActive marks runID as in progress until ctx ends or clearActive runs.
func (r *Runner) setActive(ctx context.Context, runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.activeRun, r.activeCtx = runID, ctx
}

func (r *Runner) clearActive() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.activeRun, r.activeCtx = "", nil
}

// activeRunID returns the backup in progress. A run past its job timeout is
// no longer vouched for, so a hung job cannot keep itself alive forever.
func (r *Runner) activeRunID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeCtx == nil || r.activeCtx.Err() != nil {
		return ""
	}
	return r.activeRun
}

// heartbeatLoop reports liveness while the poll loop is busy with a job.
// Revocation is left to the poll loop, which owns the stop decision.
func (r *Runner) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := r.client.Heartbeat(r.activeRunID()); err != nil {
				log.Printf("heartbeat: %v", err)
			}
		}
	}
}

// isRevokedError detects the server's revocation rejection. Only the exact
// revocation signal matches — every other error (network, 5xx, invalid
// token typos) keeps the retry loop alive.
func isRevokedError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "revoked")
}

// noteRevoked latches the revoked state and reports whether the caller
// should stop polling. Revocation is terminal: the credential will never
// work again, so retrying is pointless and log-spammy.
func (r *Runner) noteRevoked(err error) bool {
	if isRevokedError(err) {
		r.revoked = true
		return true
	}
	return false
}

func NewRunner(cfg Config, client *Client, ws *WSClient) *Runner {
	return &Runner{cfg: cfg, client: client, ws: ws}
}

// wsLog streams one lifecycle line to dashboards watching runID (no-op
// without a socket).
func (r *Runner) wsLog(runID, line string) {
	if r.ws != nil {
		r.ws.Log(runID, line)
	}
}

// cancelledByUser merges the HTTP progress flag with instant socket cancels.
func (r *Runner) cancelledByUser(runID string, flag bool) bool {
	return flag || (r.ws != nil && r.ws.Cancelled(runID))
}

// Run loops until ctx is cancelled: poll for backup runs, then restores.
// A revoked credential stops the loop (safe stopped state): the service
// shows Stopped, and re-enrollment needs a fresh token + credential reset.
// An in-flight backup is NOT killed: executeBackup runs to its next safe
// reporting point, fails its server acknowledgements, and then the loop
// exits without claiming new work.
func (r *Runner) Run(ctx context.Context) {
	log.Printf("agent polling %s every %s", r.cfg.Server, r.cfg.PollInterval)
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()

	hbCtx, stopHeartbeat := context.WithCancel(ctx)
	defer stopHeartbeat()
	go r.heartbeatLoop(hbCtx)

	// Immediate first poll, then on every tick.
	for {
		r.pollOnce(ctx)
		if r.revoked {
			log.Print("agent credential revoked by administrator — stopping poll loop (delete the stored credential and re-enroll to resume)")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Runner) pollOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	// Explicit heartbeat: the server derives ONLINE/OFFLINE from recency.
	// Revocation stops the loop (safe state); anything else just logs and
	// the work poll below retries on its own cadence (no log spam beyond
	// the normal poll interval).
	if err := r.client.Heartbeat(""); err != nil {
		if r.noteRevoked(err) {
			log.Printf("heartbeat rejected: %v", err)
			return
		}
		log.Printf("heartbeat: %v", err)
	}
	if r.pollBackups(ctx) {
		return // did backup work; restores next tick
	}
	r.pollRestores(ctx)
}

func (r *Runner) pollBackups(ctx context.Context) bool {
	runs, err := r.client.PendingRuns()
	if err != nil {
		if r.noteRevoked(err) {
			return false
		}
		log.Printf("poll runs: %v", err)
		return false
	}
	for _, run := range runs {
		if ctx.Err() != nil {
			return true
		}
		claim, err := r.client.ClaimRun(run.ID)
		if err != nil {
			if errors.Is(err, errClaimed) {
				continue
			}
			if r.noteRevoked(err) {
				return false
			}
			log.Printf("claim run %s: %v", run.ID, err)
			continue
		}
		if claim.CancelRequested {
			// Cancelled between listing and claim: nothing was produced.
			r.cancelRun(claim.Run.ID)
			return true
		}
		r.executeBackup(ctx, claim.Run.ID, &claim.Config)
		return true
	}
	return false
}

func (r *Runner) failRun(runID, msg string, err error) {
	full := msg
	if err != nil {
		full = fmt.Sprintf("%s: %v", msg, err)
	}
	log.Printf("run %s FAILED: %s", runID, full)
	r.wsLog(runID, "FAILED: "+full)
	if _, uerr := r.client.UpdateRunStatus(runID, RunStatusUpdate{Status: "FAILED", ErrorMessage: full}); uerr != nil {
		log.Printf("report failure for run %s: %v", runID, uerr)
	}
}

// cancelRun reports CANCELLED for a run the user cancelled mid-flight.
func (r *Runner) cancelRun(runID string) {
	log.Printf("run %s CANCELLED by user request", runID)
	r.wsLog(runID, "CANCELLED by user request")
	if r.ws != nil {
		r.ws.forget(runID)
	}
	if _, err := r.client.UpdateRunStatus(runID, RunStatusUpdate{Status: "CANCELLED"}); err != nil {
		log.Printf("report cancel for run %s: %v", runID, err)
	}
}

// EnsureRegistered registers the agent on first run and caches credentials.
func EnsureRegistered(cfg Config) (*state, error) {
	if s, err := loadState(cfg.StateFile); err == nil {
		return s, nil
	}
	if cfg.RegistrationKey == "" {
		return nil, fmt.Errorf("no state file (%s) and AGENT_REGISTRATION_KEY is not set; generate a token in the UI first", cfg.StateFile)
	}
	c := NewClientWithTLS(cfg.Server, "", cfg.TLSSkipVerify)
	out, err := c.Register(cfg.RegistrationKey, cfg.Hostname, Version)
	if err != nil {
		return nil, fmt.Errorf("registration failed: %w", err)
	}
	s := &state{AgentID: out.AgentID, AgentToken: out.AgentToken}
	if err := saveState(cfg.StateFile, s); err != nil {
		return nil, fmt.Errorf("save state: %w", err)
	}
	log.Printf("registered as agent %s (credentials saved to %s)", out.AgentID, cfg.StateFile)
	return s, nil
}
