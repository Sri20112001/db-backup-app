package handlers_test

import (
	"net/http"
	"testing"
)

func TestNotificationPrefs_EmailCanBeTurnedOffAndOn(t *testing.T) {
	f := setupPolicyFixture(t, "Prefs Org", "prefs@test.com")
	path := "/vaultguard/api/me/notification-prefs"

	save := func(body map[string]interface{}, wantEmail bool, wantSeverity string) {
		t.Helper()
		put := doReq(t, f.router, http.MethodPut, path, body, userAuth(f.jwt))
		if put.Code != http.StatusOK {
			t.Fatalf("save %v: %d %s", body, put.Code, put.Body.String())
		}
		get := doReq(t, f.router, http.MethodGet, path, nil, userAuth(f.jwt))
		for name, got := range map[string]map[string]interface{}{"response": decodeBody(t, put), "stored": decodeBody(t, get)} {
			if got["email_enabled"] != wantEmail || got["min_severity"] != wantSeverity {
				t.Errorf("%s after %v: %v", name, body, got)
			}
		}
	}

	save(map[string]interface{}{"email_enabled": false}, false, "info")
	save(map[string]interface{}{"min_severity": "critical"}, false, "critical")
	save(map[string]interface{}{"email_enabled": true}, true, "critical")
}
