package grpcserver

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/backup-saas/server/internal/handlers"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/services"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"gorm.io/gorm"
)

type agentConn struct {
	agentID string
	send    chan *pb.ServerCommand
	cancel  context.CancelFunc
}

type Server struct {
	pb.UnimplementedAgentServiceServer
	db            *gorm.DB
	mu            sync.RWMutex
	streams       map[string]*agentConn
	encryptionKey []byte
	mailer        *services.Mailer
}

func NewServer(db *gorm.DB, encryptionKey []byte, mailer *services.Mailer) *Server {
	return &Server{
		db:            db,
		streams:       make(map[string]*agentConn),
		encryptionKey: encryptionKey,
		mailer:        mailer,
	}
}

// DisconnectAgent terminates the active gRPC stream for an agent, if any.
// Called after token rotation so the old credential cannot be used to keep
// an existing stream alive.
func (s *Server) DisconnectAgent(agentID string) {
	s.mu.RLock()
	conn, ok := s.streams[agentID]
	s.mu.RUnlock()
	if ok {
		conn.cancel() // cancels the stream context, causing Connect() to return
	}
}

// IsAgentConnected reports whether an agent has an active stream.
func (s *Server) IsAgentConnected(agentID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.streams[agentID]
	return ok
}

func (s *Server) Start(addr string) error {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := grpc.NewServer()
	pb.RegisterAgentServiceServer(srv, s)
	log.Info().Str("addr", addr).Msg("gRPC server listening")
	return srv.Serve(lis)
}

func (s *Server) Connect(stream pb.AgentService_ConnectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}

	agent, err := s.authenticateAgent(first.AgentId, first.AgentToken)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(stream.Context())
	conn := &agentConn{
		agentID: agent.ID.String(),
		send:    make(chan *pb.ServerCommand, 16),
		cancel:  cancel,
	}
	s.mu.Lock()
	s.streams[agent.ID.String()] = conn
	s.mu.Unlock()

	now := time.Now()
	s.db.Model(agent).Updates(map[string]interface{}{
		"status":       models.AgentOnline,
		"last_seen_at": &now,
	})
	// A live connection is definitive recovery: clear any open offline alert
	// immediately instead of waiting for the monitor's next tick.
	services.ResolveAlerts(s.db, agent.OrganizationID, models.AlertAgentOffline,
		"agent-offline:"+agent.ID.String())
	log.Info().Str("agent_id", agent.ID.String()).Msg("agent connected")

	defer func() {
		s.mu.Lock()
		delete(s.streams, agent.ID.String())
		s.mu.Unlock()
		s.db.Model(agent).Update("status", models.AgentOffline)
		cancel()
		log.Info().Str("agent_id", agent.ID.String()).Msg("agent disconnected")
	}()

	s.handleEvent(agent, first)

	recvErr := make(chan error, 1)
	go func() {
		for {
			evt, err := stream.Recv()
			if err != nil {
				recvErr <- err
				return
			}
			s.handleEvent(agent, evt)
		}
	}()

	for {
		select {
		case cmd := <-conn.send:
			if err := stream.Send(cmd); err != nil {
				return err
			}
		case err := <-recvErr:
			return err
		case <-ctx.Done():
			return nil
		}
	}
}

// agentRuns and agentRestores scope a query to the agent's own work: run and
// restore IDs in agent messages are claims, not proof.
func (s *Server) agentRuns(agent *models.Agent, runID string) *gorm.DB {
	return s.db.Model(&models.BackupRun{}).
		Where("id = ? AND agent_id = ? AND organization_id = ?", runID, agent.ID, agent.OrganizationID)
}

func (s *Server) agentRestores(agent *models.Agent, restoreID string) *gorm.DB {
	return s.db.Model(&models.RestoreJob{}).
		Where("id = ? AND agent_id = ? AND organization_id = ?", restoreID, agent.ID, agent.OrganizationID)
}

// pathAllowed reports whether the agent may record p for one of its runs.
func (s *Server) pathAllowed(agent *models.Agent, runID, p string) bool {
	var run models.BackupRun
	if err := s.agentRuns(agent, runID).First(&run).Error; err != nil {
		return false
	}
	return services.StoragePathAllowed(s.db, run.StorageTargetID, p)
}

func (s *Server) handleEvent(agent *models.Agent, evt *pb.AgentEvent) {
	now := time.Now()
	s.db.Model(agent).Update("last_seen_at", &now)

	switch p := evt.Payload.(type) {
	case *pb.AgentEvent_Connected:
		s.db.Model(agent).Updates(map[string]interface{}{
			"name":    p.Connected.Hostname,
			"version": p.Connected.Version,
		})
	case *pb.AgentEvent_Health:
		log.Debug().Str("agent_id", agent.ID.String()).Bool("healthy", p.Health.Healthy).Msg("agent health")

	case *pb.AgentEvent_BackupStarted:
		s.agentRuns(agent, p.BackupStarted.RunId).
			Updates(map[string]interface{}{"status": models.RunRunning, "started_at": &now})

	case *pb.AgentEvent_BackupProgress:
		s.agentRuns(agent, p.BackupProgress.RunId).
			Updates(map[string]interface{}{
				"status":           models.RunUploading,
				"bytes_read":       p.BackupProgress.BytesRead,
				"bytes_compressed": p.BackupProgress.BytesCompressed,
				"bytes_uploaded":   p.BackupProgress.BytesUploaded,
			})

	case *pb.AgentEvent_BackupCompleted:
		if !s.pathAllowed(agent, p.BackupCompleted.RunId, p.BackupCompleted.StoragePath) {
			log.Warn().Str("agent_id", agent.ID.String()).Str("run_id", p.BackupCompleted.RunId).
				Msg("agent reported a file outside the storage target, ignoring")
			return
		}
		s.agentRuns(agent, p.BackupCompleted.RunId).
			Updates(map[string]interface{}{
				"status":           models.RunCompleted,
				"completed_at":     &now,
				"bytes_read":       p.BackupCompleted.BytesRead,
				"bytes_compressed": p.BackupCompleted.BytesCompressed,
				"bytes_uploaded":   p.BackupCompleted.BytesUploaded,
				"checksum":         p.BackupCompleted.Checksum,
				"storage_path":     p.BackupCompleted.StoragePath,
			})

	case *pb.AgentEvent_BackupFailed:
		var run models.BackupRun
		if err := s.agentRuns(agent, p.BackupFailed.RunId).First(&run).Error; err != nil {
			return
		}
		s.agentRuns(agent, p.BackupFailed.RunId).
			Updates(map[string]interface{}{
				"status":        models.RunFailed,
				"completed_at":  &now,
				"error_message": p.BackupFailed.Error,
			})
		agentID := agent.ID
		jobID := &run.BackupJobID
		// Dedup key on the run id: a retried/duplicated event for the same
		// run coalesces into the firing alert instead of spamming email.
		services.RaiseAlert(s.db, s.mailer, services.AlertInput{
			OrgID:        agent.OrganizationID,
			Type:         models.AlertBackupFailed,
			Title:        "Backup Failed",
			Message:      p.BackupFailed.Error,
			AgentID:      &agentID,
			BackupJobID:  jobID,
			DedupKey:     "backup-failed:run:" + p.BackupFailed.RunId,
			EmailSubject: "[VaultGuard] Backup Failed",
			EmailBody:    "Backup failed on agent " + agent.Name + ":\n\n" + p.BackupFailed.Error,
		})

	case *pb.AgentEvent_RestoreStarted:
		s.agentRestores(agent, p.RestoreStarted.RestoreId).
			Updates(map[string]interface{}{"status": models.RestoreRunning, "started_at": &now})

	case *pb.AgentEvent_RestoreCompleted:
		s.agentRestores(agent, p.RestoreCompleted.RestoreId).
			Updates(map[string]interface{}{"status": models.RestoreCompleted, "completed_at": &now})

	case *pb.AgentEvent_RestoreFailed:
		s.agentRestores(agent, p.RestoreFailed.RestoreId).
			Updates(map[string]interface{}{
				"status":        models.RestoreFailed,
				"completed_at":  &now,
				"error_message": p.RestoreFailed.Error,
			})
		// RESTORE_FAILED was defined but never raised — wire it here so the
		// restore failure is visible in the alert stream and via email.
		var restore models.RestoreJob
		if err := s.agentRestores(agent, p.RestoreFailed.RestoreId).First(&restore).Error; err == nil {
			agentID := agent.ID
			services.RaiseAlert(s.db, s.mailer, services.AlertInput{
				OrgID:        restore.OrganizationID,
				Type:         models.AlertRestoreFailed,
				Title:        "Restore Failed",
				Message:      p.RestoreFailed.Error,
				AgentID:      &agentID,
				DedupKey:     "restore-failed:" + restore.ID.String(),
				EmailSubject: "[VaultGuard] Restore Failed",
				EmailBody:    "Restore " + restore.ID.String() + " failed on agent " + agent.Name + ":\n\n" + p.RestoreFailed.Error,
			})
		}
	}
}

func (s *Server) ReportProgress(_ context.Context, req *pb.ProgressRequest) (*pb.ProgressResponse, error) {
	agent, err := s.authenticateAgent(req.AgentId, req.AgentToken)
	if err != nil {
		return nil, err
	}
	if !s.pathAllowed(agent, req.RunId, req.StoragePath) {
		return nil, errors.New("storage_path is outside the storage target")
	}
	now := time.Now()
	updates := map[string]interface{}{
		"bytes_read":       req.BytesRead,
		"bytes_compressed": req.BytesCompressed,
		"bytes_uploaded":   req.BytesUploaded,
	}
	if req.Status != "" {
		updates["status"] = req.Status
	}
	if req.Status == string(models.RunCompleted) || req.Status == string(models.RunFailed) {
		updates["completed_at"] = &now
	}
	if req.Checksum != "" {
		updates["checksum"] = req.Checksum
	}
	if req.StoragePath != "" {
		updates["storage_path"] = req.StoragePath
	}
	if req.Error != "" {
		updates["error_message"] = req.Error
	}
	res := s.agentRuns(agent, req.RunId).Updates(updates)
	return &pb.ProgressResponse{Accepted: res.Error == nil && res.RowsAffected > 0}, nil
}

func (s *Server) GetJobConfig(_ context.Context, req *pb.JobConfigRequest) (*pb.JobConfigResponse, error) {
	agent, err := s.authenticateAgent(req.AgentId, req.AgentToken)
	if err != nil {
		return nil, err
	}

	var job models.BackupJob
	if err := s.db.Preload("Schedule").Preload("StorageTarget").Preload("Connection").
		Where("id = ? AND agent_id = ? AND organization_id = ?", req.JobId, agent.ID, agent.OrganizationID).First(&job).Error; err != nil {
		return nil, err
	}
	if job.StorageTarget.OrganizationID != agent.OrganizationID {
		return nil, errors.New("storage target not found")
	}

	resp := &pb.JobConfigResponse{
		JobId:           job.ID.String(),
		SourceType:      string(job.SourceType),
		SourcePath:      job.SourcePath,
		SourceDatabase:  job.SourceDatabase,
		IncludePatterns: job.IncludePatterns,
		ExcludePatterns: job.ExcludePatterns,
		Mode:            string(job.Mode),
		Encrypted:       job.Encrypted,
		StorageType:     string(job.StorageTarget.Type),
		StorageBucket:   job.StorageTarget.Bucket,
		StorageRegion:   job.StorageTarget.Region,
		StorageEndpoint: job.StorageTarget.Endpoint,
		StoragePath:     job.StorageTarget.Path,
	}
	if job.ConnectionID != nil {
		resp.ConnectionId = job.ConnectionID.String()
	}
	if job.Schedule != nil {
		resp.CronExpr = job.Schedule.CronExpr
	}
	// Decrypt credentials before sending to agent
	access, err := handlers.DecryptCredential(s.encryptionKey, job.StorageTarget.EncryptedAccessKey)
	if err == nil {
		resp.StorageAccessKey = access
	}
	secret, err := handlers.DecryptCredential(s.encryptionKey, job.StorageTarget.EncryptedSecretKey)
	if err == nil {
		resp.StorageSecretKey = secret
	}
	return resp, nil
}

// SendCommand dispatches a command to a connected agent by ID.
func (s *Server) SendCommand(agentID string, cmd *pb.ServerCommand) bool {
	s.mu.RLock()
	conn, ok := s.streams[agentID]
	s.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case conn.send <- cmd:
		return true
	default:
		return false
	}
}

func (s *Server) authenticateAgent(agentID, token string) (*models.Agent, error) {
	var agent models.Agent
	if err := s.db.Where("id = ?", agentID).First(&agent).Error; err != nil {
		return nil, errors.New("agent not found")
	}
	if agent.TokenHash == nil || bcrypt.CompareHashAndPassword([]byte(*agent.TokenHash), []byte(token)) != nil {
		return nil, errors.New("invalid agent token")
	}
	if agent.RevokedAt != nil {
		return nil, errors.New("agent revoked")
	}
	return &agent, nil
}
