// Regression tests for cross-tenant and privilege checks. DB-gated via
// testutil.OpenDB.
package handlers_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/backup-saas/server/internal/middleware"
	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/testutil"
	"github.com/google/uuid"
)

func TestJobCreate_RejectsForeignAgentAndStorage(t *testing.T) {
	f := setupPolicyFixture(t, "Create Guard Org", "createguard@test.com")
	other := testutil.CreateOrg(t, f.db, "Other Org", f.owner.ID)
	foreignAgent := testutil.CreateAgent(t, f.db, other.ID, "tok-"+uuid.New().String())
	foreignStorage := f.addStorage(t, other.ID)

	for field, id := range map[string]string{
		"agent_id": foreignAgent.ID.String(), "storage_target_id": foreignStorage.ID.String(),
	} {
		rec := doReq(t, f.router, "POST",
			"/vaultguard/api/organizations/"+f.org.ID.String()+"/backup-jobs",
			map[string]interface{}{
				"agent_id": f.agent.ID.String(), "storage_target_id": f.storage.ID.String(),
				"name": "steal-" + uuid.New().String()[:8], "source_type": "FILESYSTEM",
				"source_path": t.TempDir(), field: id,
			}, userAuth(f.jwt))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("create with foreign %s: got %d, want 400", field, rec.Code)
		}
	}
}

func TestInvite_RequiresExistingAccount(t *testing.T) {
	f := setupEnrollFixture(t, "Invite Org", "inviter@test.com")
	email := "nobody-" + uuid.New().String()[:8] + "@test.com"
	rec := doReq(t, f.router, "POST",
		"/vaultguard/api/organizations/"+f.org.ID.String()+"/members",
		map[string]interface{}{"email": email, "password": "chosen-by-admin", "role": "VIEWER"},
		userAuth(f.jwt))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invite unknown email: got %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	var n int64
	f.db.Model(&models.User{}).Where("email = ?", email).Count(&n)
	if n != 0 {
		t.Errorf("an account was created for an unknown email by an admin")
	}
}

func TestMembers_AdminCannotEscalate(t *testing.T) {
	f := setupEnrollFixture(t, "Escalate Org", "boss@test.com")
	admin := testutil.CreateUser(t, f.db, "admin-"+uuid.New().String()[:8]+"@test.com", "password-123")
	if err := f.db.Create(&models.OrganizationMember{OrganizationID: f.org.ID, UserID: admin.ID, Role: models.RoleAdmin}).Error; err != nil {
		t.Fatalf("add admin: %v", err)
	}
	adminJWT, err := middleware.GenerateAccessToken(admin.ID.String(), admin.Email, testJWTSecret, time.Hour)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	base := "/vaultguard/api/organizations/" + f.org.ID.String() + "/members"

	// Admin cannot grant the owner role by inviting an existing user...
	if rec := doReq(t, f.router, "POST", base,
		map[string]interface{}{"email": f.owner.Email, "role": "OWNER"}, userAuth(adminJWT)); rec.Code != http.StatusForbidden {
		t.Errorf("admin granting owner via invite: got %d, want 403", rec.Code)
	}
	// ...cannot change the owner's role...
	if rec := doReq(t, f.router, "PUT", base+"/"+f.owner.ID.String()+"/role",
		map[string]interface{}{"role": "VIEWER"}, userAuth(adminJWT)); rec.Code != http.StatusForbidden {
		t.Errorf("admin changing owner's role: got %d, want 403", rec.Code)
	}
	// ...cannot remove the owner...
	if rec := doReq(t, f.router, "DELETE", base+"/"+f.owner.ID.String(), nil, userAuth(adminJWT)); rec.Code != http.StatusForbidden {
		t.Errorf("admin removing owner: got %d, want 403", rec.Code)
	}
	// ...and cannot change their own role.
	if rec := doReq(t, f.router, "PUT", base+"/"+admin.ID.String()+"/role",
		map[string]interface{}{"role": "OWNER"}, userAuth(adminJWT)); rec.Code != http.StatusForbidden {
		t.Errorf("admin promoting self: got %d, want 403", rec.Code)
	}
}
