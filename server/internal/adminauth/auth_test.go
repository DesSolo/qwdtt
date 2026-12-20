package adminauth

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestAdminAuthorizationUsesBearerToken(t *testing.T) {
	guard := New("test-admin-token")

	legacy := httptest.NewRequest("GET", "/admin/passwords", nil)
	legacy.Header.Set("X-Admin-Password", "test-admin-token")
	if guard.Authorized(legacy) {
		t.Fatal("legacy header must not authorize")
	}

	wrong := httptest.NewRequest("GET", "/admin/passwords", nil)
	wrong.Header.Set("Authorization", "Bearer wrong-token")
	if guard.Authorized(wrong) {
		t.Fatal("wrong bearer token must not authorize")
	}

	valid := httptest.NewRequest("GET", "/admin/passwords", nil)
	valid.Header.Set("Authorization", "Bearer test-admin-token")
	if !guard.Authorized(valid) {
		t.Fatal("valid bearer token must authorize")
	}
}

func TestBlockIsLocalAndTemporary(t *testing.T) {
	g := New("token")
	now := time.Now()
	for range 5 {
		g.record("first", false, now)
	}
	if g.record("first", true, now) || !g.record("second", true, now) || !g.record("first", true, now.Add(5*time.Minute)) {
		t.Fatal("incorrect lockout")
	}
}
