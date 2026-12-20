package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/admin"
	"github.com/DesSolo/qwdtt/server/internal/config"
	"github.com/DesSolo/qwdtt/server/internal/storage"
)

func TestServerIsolation(t *testing.T) {
	t.Parallel()
	newInstance := func(token string) *Server {
		t.Helper()
		dir := t.TempDir()
		if err := storage.Write(filepath.Join(dir, "passwords.json"), map[string]any{"passwords": map[string]any{"shared": map[string]string{"device_id": "phone"}}}); err != nil {
			t.Fatal(err)
		}
		s, err := New(config.Config{ConfigDir: dir, MainPass: "owner", AdminToken: token})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := newInstance("one"), newInstance("two")
	auth := func(s *Server, token string) int {
		req := httptest.NewRequest(http.MethodGet, "/admin/passwords", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		admin.Handler(s.cfg.AdminToken, s.access, s.diag).ServeHTTP(response, req)
		return response.Code
	}
	if auth(a, "one") != 200 || auth(b, "one") != 401 {
		t.Fatal("administrative tokens shared")
	}
	defer a.meter.Track("phone")()
	if a.access.Active([]string{"phone"}) != 1 || b.access.Active([]string{"phone"}) != 0 {
		t.Fatal("active counters shared")
	}
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	defer b.access.TrackConnection("shared", "phone", peer)()
	if _, err := a.access.Deactivate("shared"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("unrelated connection closed")
	}
	if b.access.List()["shared"].IsDeactivated || b.keys.Count() != 2 || a.keys.Count() != 1 {
		t.Fatal("credential state shared")
	}
}
