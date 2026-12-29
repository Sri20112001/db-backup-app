// Security regression tests: one customer must not reach another's data, or
// the server itself. DB-gated via testutil.OpenDB.
package handlers_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/api"
	"github.com/backup-saas/server/internal/config"
	"github.com/backup-saas/server/internal/grpcserver"
	"github.com/backup-saas/server/internal/middleware"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/netguard"
	"github.com/backup-saas/server/internal/testutil"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/google/uuid"
)

// hostedMode rebuilds the fixture's router the way HOSTED_MODE=true does.
func (f *enrollFixture) hostedMode(t *testing.T) {
	t.Helper()
	cfg := &config.Config{
		JWTSecret: testJWTSecret, JWTRefreshSecret: testJWTSecret + "-refresh",
		EncryptionKeyBytes: make([]byte, 32), HostedMode: true, PublicURL: "https://vault.test/vaultguard",
	}
	f.router = api.NewRouter(f.db, cfg, grpcserver.NewServer(f.db, cfg.EncryptionKeyBytes, nil), nil)
	netguard.SetPublicOnly(true)
	t.Cleanup(func() { netguard.SetPublicOnly(false) })
}

func (f *enrollFixture) orgPath() string {
	return "/vaultguard/api/organizations/" + f.org.ID.String()
}

func TestJobCreate_RejectsForeignAgentAndStorage(t *testing.T) {
	f := setupPolicyFixture(t, "Create Org", "create@test.com")
	other := testutil.CreateOrg(t, f.db, "Victim Org", f.owner.ID)
	agent := testutil.CreateAgent(t, f.db, other.ID, "tok-"+uuid.New().String())
	storage := f.addStorage(t, other.ID)

	for field, id := range map[string]string{
		"agent_id": agent.ID.String(), "storage_target_id": storage.ID.String(),
	} {
		body := map[string]interface{}{
			"agent_id": f.agent.ID.String(), "storage_target_id": f.storage.ID.String(),
			"name": "steal", "source_type": "FILESYSTEM", "source_path": "/",
		}
		body[field] = id
		if rec := doReq(t, f.router, "POST", f.orgPath()+"/backup-jobs", body, userAuth(f.jwt)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s from another organization: got %d, want 400", field, rec.Code)
		}
	}
}

// A job saved by an older release may still point at a foreign target or agent.
func TestClaim_NeverCrossesOrganizations(t *testing.T) {
	f := setupPolicyFixture(t, "Claim Org", "claim@test.com")
	other := testutil.CreateOrg(t, f.db, "Claim Victim", f.owner.ID)
	storage := f.addStorage(t, other.ID)
	jobID := f.createJob(t, nil)

	run := f.createRun(t, jobID, models.RunPending, 0)
	f.db.Model(&run).Update("storage_target_id", storage.ID)
	rec := doReq(t, f.router, "POST", "/vaultguard/api/agent/runs/"+run.ID.String()+"/claim", nil, agentAuth(f.agent.ID.String(), f.rawTok))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), filepath.Base(storage.Path)) ||
		decodeBody(t, rec)["config"].(map[string]interface{})["storage_type"] != "" {
		t.Errorf("claim exposed a foreign storage target: %d %s", rec.Code, rec.Body)
	}

	run2 := f.createRun(t, jobID, models.RunPending, 0)
	f.db.Model(&run2).Update("organization_id", other.ID)
	rec = doReq(t, f.router, "POST", "/vaultguard/api/agent/runs/"+run2.ID.String()+"/claim", nil, agentAuth(f.agent.ID.String(), f.rawTok))
	if rec.Code != http.StatusNotFound {
		t.Errorf("agent claimed another organization's run: %d", rec.Code)
	}
}

func TestArtifact_PathMustBeInsideTarget(t *testing.T) {
	f := setupPolicyFixture(t, "Path Org", "path@test.com")
	run := f.createRun(t, f.createJob(t, nil), models.RunRunning, 0)
	post := func(p string) int {
		return doReq(t, f.router, "POST", "/vaultguard/api/backup-runs/"+run.ID.String()+"/artifacts",
			map[string]interface{}{"name": "a-" + uuid.New().String(), "storage_path": p}, agentAuth(f.agent.ID.String(), f.rawTok)).Code
	}
	if got := post(filepath.Join(f.storage.Path, "a.tar")); got != http.StatusCreated {
		t.Errorf("path inside the target: got %d, want 201", got)
	}
	for _, p := range []string{"/etc/passwd", f.storage.Path + "/../x.tar"} {
		if got := post(p); got != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", p, got)
		}
	}
}

func TestGRPC_AgentCannotTouchForeignRuns(t *testing.T) {
	f := setupPolicyFixture(t, "gRPC Org", "grpc@test.com")
	attackerOrg := testutil.CreateOrg(t, f.db, "gRPC Attacker", f.owner.ID)
	attacker := testutil.CreateAgent(t, f.db, attackerOrg.ID, "attacker-token")
	run := f.createRun(t, f.createJob(t, nil), models.RunRunning, 0)
	srv := grpcserver.NewServer(f.db, make([]byte, 32), nil)

	report := func(agent models.Agent, token, p string) bool {
		res, err := srv.ReportProgress(t.Context(), &pb.ProgressRequest{
			AgentId: agent.ID.String(), AgentToken: token, RunId: run.ID.String(), StoragePath: p, BytesRead: 7})
		return err == nil && res.Accepted
	}
	if report(attacker, "attacker-token", "") {
		t.Error("another organization's agent updated the run")
	}
	if report(f.agent, f.rawTok, "/etc/passwd") {
		t.Error("a path outside the storage target was accepted")
	}
	if !report(f.agent, f.rawTok, filepath.Join(f.storage.Path, "ok.tar")) {
		t.Error("the run's own agent was refused")
	}
}

func TestHostedMode_KeepsAwayFromServer(t *testing.T) {
	f := setupPolicyFixture(t, "Hosted Org", "hosted@test.com")
	f.hostedMode(t)
	auth := userAuth(f.jwt)

	rec := doReq(t, f.router, "POST", f.orgPath()+"/connections", map[string]interface{}{
		"name": "internal", "type": "POSTGRES", "agent_id": f.agent.ID.String(), "host": "127.0.0.1", "port": 55432, "username": "postgres",
	}, auth)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create connection: %d %s", rec.Code, rec.Body)
	}
	id := decodeBody(t, rec)["id"].(string)
	t.Cleanup(func() { f.db.Unscoped().Where("id = ?", id).Delete(&models.DatabaseConnection{}) })
	for _, typ := range []string{"POSTGRES", "MSSQL", "MONGODB"} {
		f.db.Model(&models.DatabaseConnection{}).Where("id = ?", id).Update("type", typ)
		rec = doReq(t, f.router, "POST", f.orgPath()+"/connections/"+id+"/test", nil, auth)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "private network") {
			t.Errorf("%s test reached a loopback address: %d %s", typ, rec.Code, rec.Body)
		}
	}

	p := filepath.Join(f.storage.Path, "server-file")
	if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	run := f.createRun(t, f.createJob(t, nil), models.RunCompleted, time.Hour)
	f.db.Model(&run).Updates(map[string]interface{}{"checksum": "abc", "storage_path": p})
	if rec := doReq(t, f.router, "POST", f.orgPath()+"/backup-runs/"+run.ID.String()+"/verify", nil, auth); rec.Code != http.StatusBadRequest {
		t.Errorf("verify read a file on the server: %d %s", rec.Code, rec.Body)
	}
	if rec := doReq(t, f.router, "POST", f.orgPath()+"/storage-regions", map[string]interface{}{"code": "x1", "name": "X"}, auth); rec.Code != http.StatusForbidden {
		t.Errorf("shared region list changed: %d", rec.Code)
	}
	// No mail server configured: the link must not be handed to the inviter.
	if rec := doReq(t, f.router, "POST", f.orgPath()+"/invitations", map[string]interface{}{"email": "ceo@victim.test", "role": "VIEWER"}, auth); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("invitation without email: %d %s", rec.Code, rec.Body)
	}
}

func TestLoginLimit_IgnoresForgedAddresses(t *testing.T) {
	f := setupEnrollFixture(t, "Limit Org", "limit@test.com")
	last := 0
	for i := 0; i < 12; i++ {
		// httptest requests come from 192.0.2.1, a public address.
		last = doReq(t, f.router, "POST", "/vaultguard/api/auth/login", map[string]interface{}{"email": "nobody", "password": "x"},
			map[string]string{"X-Forwarded-For": "203.0.113." + string(rune('0'+i%10))}).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("forged X-Forwarded-For bypassed the login limit: %d", last)
	}
}

// --- Members and invitations ---

func (f *enrollFixture) member(t *testing.T, role models.MemberRole) (models.User, string) {
	t.Helper()
	u := testutil.CreateUser(t, f.db, "m@test.com", "password123")
	if err := f.db.Create(&models.OrganizationMember{OrganizationID: f.org.ID, UserID: u.ID, Role: role}).Error; err != nil {
		t.Fatal(err)
	}
	jwt, err := middleware.GenerateAccessToken(u.ID.String(), u.Email, testJWTSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Unscoped().Where("user_id = ?", u.ID).Delete(&models.OrganizationMember{}) })
	return u, jwt
}

func TestMembers_OwnerProtection(t *testing.T) {
	f := setupEnrollFixture(t, "Owner Org", "owner@test.com")
	admin, adminJWT := f.member(t, models.RoleAdmin)
	viewer, _ := f.member(t, models.RoleViewer)
	setRole := func(jwt string, id uuid.UUID, role string) int {
		return doReq(t, f.router, "PUT", f.orgPath()+"/members/"+id.String()+"/role", map[string]interface{}{"role": role}, userAuth(jwt)).Code
	}
	remove := func(jwt string, id uuid.UUID) int {
		return doReq(t, f.router, "DELETE", f.orgPath()+"/members/"+id.String(), nil, userAuth(jwt)).Code
	}
	for name, got := range map[string][2]int{
		"admin makes self owner": {setRole(adminJWT, admin.ID, "OWNER"), 403},
		"admin demotes owner":    {setRole(adminJWT, f.owner.ID, "VIEWER"), 403},
		"admin removes owner":    {remove(adminJWT, f.owner.ID), 403},
		"unknown role":           {setRole(f.jwt, viewer.ID, "ROOT"), 400},
		"last owner steps down":  {setRole(f.jwt, f.owner.ID, "ADMIN"), 409},
		"last owner leaves":      {remove(f.jwt, f.owner.ID), 409},
		"admin changes a viewer": {setRole(adminJWT, viewer.ID, "OPERATOR"), 200},
		"unknown member":         {remove(f.jwt, uuid.New()), 404},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: got %d, want %d", name, got[0], got[1])
		}
	}
	if got := setRole(f.jwt, admin.ID, "OWNER"); got != 200 {
		t.Fatalf("owner promotes admin: %d", got)
	}
	if got := setRole(f.jwt, f.owner.ID, "ADMIN"); got != 200 {
		t.Errorf("one of two owners steps down: %d", got)
	}
	if got := remove(adminJWT, viewer.ID); got != 204 {
		t.Errorf("remove a member: %d", got)
	}
}

func TestInvitations(t *testing.T) {
	f := setupEnrollFixture(t, "Invite Org", "inviter@test.com")
	t.Cleanup(func() { f.db.Unscoped().Where("organization_id = ?", f.org.ID).Delete(&models.Invitation{}) })
	_, adminJWT := f.member(t, models.RoleAdmin)
	const authPath = "/vaultguard/api/auth/invitations"
	invite := func(jwt, email, role string) (int, map[string]interface{}) {
		rec := doReq(t, f.router, "POST", f.orgPath()+"/invitations", map[string]interface{}{"email": email, "role": role}, userAuth(jwt))
		return rec.Code, decodeBody(t, rec)
	}
	accept := func(token, name, password string) int {
		return doReq(t, f.router, "POST", authPath+"/accept", map[string]interface{}{"token": token, "name": name, "password": password}, nil).Code
	}
	email := "new-" + uuid.New().String()[:8] + "@test.com"
	t.Cleanup(func() { f.db.Unscoped().Where("email = ?", email).Delete(&models.User{}) })

	if code, _ := invite(adminJWT, email, "OWNER"); code != 403 {
		t.Errorf("admin invited an owner: %d", code)
	}
	_, first := invite(adminJWT, email, "VIEWER")
	code, second := invite(f.jwt, email, "OPERATOR")
	if code != 201 {
		t.Fatalf("invite: %d %v", code, second)
	}
	// No account exists until the invited person accepts.
	var users int64
	f.db.Model(&models.User{}).Where("email = ?", email).Count(&users)
	if users != 0 {
		t.Error("inviting created an account")
	}
	if got := accept(first["token"].(string), "New", "password123"); got != 404 {
		t.Errorf("replaced link still works: %d", got)
	}
	token := second["token"].(string)
	rec := doReq(t, f.router, "POST", authPath+"/lookup", map[string]interface{}{"token": token}, nil)
	if rec.Code != 200 || decodeBody(t, rec)["has_account"] != false {
		t.Errorf("lookup: %d %s", rec.Code, rec.Body)
	}
	if got := accept(token, "New", "password123"); got != 200 {
		t.Fatalf("accept: %d", got)
	}
	if got := accept(token, "New", "password123"); got != 404 {
		t.Errorf("link worked twice: %d", got)
	}
	var m models.OrganizationMember
	if err := f.db.Joins("JOIN users ON users.id = organization_members.user_id").
		Where("users.email = ? AND organization_id = ?", email, f.org.ID).First(&m).Error; err != nil || m.Role != models.RoleOperator {
		t.Errorf("membership: %v role %s", err, m.Role)
	}
	if code, _ := invite(f.jwt, email, "VIEWER"); code != 409 {
		t.Errorf("invited an existing member: %d", code)
	}
}

func TestInvitations_ExistingAccountExpiryAndLimit(t *testing.T) {
	f := setupEnrollFixture(t, "Invite2 Org", "inviter2@test.com")
	t.Cleanup(func() { f.db.Unscoped().Where("organization_id = ?", f.org.ID).Delete(&models.Invitation{}) })
	existing := testutil.CreateUser(t, f.db, "existing@test.com", "their-password")
	invite := func(email string) (int, string, string) {
		rec := doReq(t, f.router, "POST", f.orgPath()+"/invitations", map[string]interface{}{"email": email, "role": "VIEWER"}, userAuth(f.jwt))
		b := decodeBody(t, rec)
		token, _ := b["token"].(string)
		id, _ := b["id"].(string)
		return rec.Code, token, id
	}
	accept := func(token, password string) int {
		return doReq(t, f.router, "POST", "/vaultguard/api/auth/invitations/accept", map[string]interface{}{"token": token, "name": "X", "password": password}, nil).Code
	}
	_, token, id := invite(existing.Email)
	if got := accept(token, "guessed-password"); got != 400 {
		t.Errorf("joined an existing account with the wrong password: %d", got)
	}
	f.db.Model(&models.Invitation{}).Where("id = ?", id).Update("expires_at", time.Now().Add(-time.Minute))
	if got := accept(token, "their-password"); got != 404 {
		t.Errorf("expired link: %d", got)
	}
	_, token, id = invite(existing.Email)
	if got := doReq(t, f.router, "DELETE", f.orgPath()+"/invitations/"+id, nil, userAuth(f.jwt)).Code; got != 204 {
		t.Errorf("revoke: %d", got)
	}
	if got := accept(token, "their-password"); got != 404 {
		t.Errorf("revoked link: %d", got)
	}
	_, token, _ = invite(existing.Email)
	if got := accept(token, "their-password"); got != 200 {
		t.Errorf("existing account accept: %d", got)
	}
	// Owner + existing = 2 members; one pending invitation takes the last seat.
	f.db.Model(&models.Organization{}).Where("id = ?", f.org.ID).Update("user_limit", 3)
	if code, _, _ := invite("a@limit.test"); code != 201 {
		t.Errorf("last seat: %d", code)
	}
	if code, _, _ := invite("b@limit.test"); code != 422 {
		t.Errorf("over the limit: %d", code)
	}
}
