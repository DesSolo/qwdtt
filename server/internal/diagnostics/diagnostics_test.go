package diagnostics

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/access"
	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/storage"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

// Тот же вектор, что в client/netdiag_test.go.
const (
	diagVectorToken = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	diagVectorKey   = "0f2aecd3cd0a9fca825b30c36f38e91e2e81e5a8e4abafd8e758c76fb351702e"
)

func vectorSecret() []byte {
	s := make([]byte, 32)
	for i := range s {
		s[i] = byte(i)
	}
	return s
}

func TestDiagKeyVector(t *testing.T) {
	if got := diagTokenFromSecret(vectorSecret()); got != diagVectorToken {
		t.Fatalf("token %s", got)
	}
	key, err := deriveDiagKey(vectorSecret())
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(key); got != diagVectorKey {
		t.Fatalf("key %s", got)
	}
}

func TestLoadOrCreateDiagSecretPersists(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(a) != hex.EncodeToString(b) || len(a) != 32 {
		t.Fatal("diag secret must survive restarts")
	}
}

// ─── Стенд: настоящий wrapPacketListener ───

type diagTestServer struct {
	diag    *State
	svc     *access.Service
	addr    *net.UDPAddr
	results chan error
}

func setupDiagServer(t *testing.T) *diagTestServer {
	t.Helper()
	db := &access.Database{
		MainPassword: "main-pass",
		Passwords: map[string]*access.Entry{
			"good":    {MaxDevices: 1, DeviceIDs: []string{"dev-1"}},
			"old":     {MaxDevices: 1, ExpiresAt: time.Now().Add(-time.Hour).Unix()},
			"off":     {MaxDevices: 1, IsDeactivated: true},
			"full":    {MaxDevices: 1, DeviceIDs: []string{"someone-else"}},
			"roomy":   {MaxDevices: 3, DeviceIDs: []string{"x"}},
			"expired": {ExpiresAt: 1},
		},
		Devices: map[string]*access.Device{},
	}
	dir := t.TempDir()
	if err := storage.Write(filepath.Join(dir, "passwords.json"), db); err != nil {
		t.Fatal(err)
	}
	keys := transport.NewKeyStore()
	svc, err := access.Open(dir, "main-pass", keys, stats.New())
	if err != nil {
		t.Fatal(err)
	}
	serverDiag := New(svc.Status)
	if err := serverDiag.Configure(vectorSecret()); err != nil {
		t.Fatal(err)
	}
	serverDiag.SetPort("dtls", "0.0.0.0:56000")
	serverDiag.SetPort("raw", "0.0.0.0:56003")

	ln, err := transport.ListenWrapped("dtls", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")}, keys, serverDiag)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &diagTestServer{diag: serverDiag, svc: svc, addr: ln.Addr().(*net.UDPAddr), results: make(chan error, 64)}
	go func() {
		for {
			pc, _, err := ln.Accept()
			if err != nil {
				return
			}
			go func(pc net.PacketConn) {
				defer pc.Close()
				buf := make([]byte, 1600)
				_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
				_, _, err := pc.ReadFrom(buf)
				s.results <- err
			}(pc)
		}
	}()
	return s
}

func clientProbe(t *testing.T, srv *diagTestServer, key []byte, req diagRequest) (*diagReply, int) {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	body, _ := json.Marshal(req)
	payload := append([]byte(diagRequestMagic), body...)
	cfg, _ := transport.NewObfsConfig("audio")
	st, _ := transport.NewObfsState()
	wire, err := transport.WrapPacket(key, payload, cfg, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WriteToUDP(wire, srv.addr); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	buf := make([]byte, 2048)
	n, err := c.Read(buf)
	if err != nil {
		return nil, 0
	}
	plain := make([]byte, 2048)
	m, err := transport.UnwrapPacket(key, buf[:n], plain)
	if err != nil {
		t.Fatalf("reply does not decrypt with the probe key: %v", err)
	}
	if !strings.HasPrefix(string(plain[:m]), diagReplyMagic) {
		t.Fatalf("not a diag reply: %q", plain[:m])
	}
	var r diagReply
	if err := json.Unmarshal(plain[len(diagReplyMagic):m], &r); err != nil {
		t.Fatal(err)
	}
	if r.Nonce != req.Nonce {
		t.Fatalf("nonce mismatch")
	}
	return &r, m
}

func nonce(i int) string { return strings.Repeat("0", 30) + hex.EncodeToString([]byte{byte(i)}) }

func TestDiagProbeWithPasswordKey(t *testing.T) {
	srv := setupDiagServer(t)
	key, _ := transport.DeriveKey("good")
	r, _ := clientProbe(t, srv, key, diagRequest{Nonce: nonce(1), Time: time.Now().Unix(), Device: "dev-1"})
	if r == nil || r.Status != diagStatusOK || r.Listener != "dtls" || r.Ports["raw"] != 56003 {
		t.Fatalf("reply %+v", r)
	}
	if err := <-srv.results; !errors.Is(err, transport.ErrDiagnosticProbe) {
		t.Fatalf("connection must end with transport.ErrDiagnosticProbe, got %v", err)
	}
}

func TestDiagProbeWithServerKey(t *testing.T) {
	srv := setupDiagServer(t)
	dkey, _ := deriveDiagKey(vectorSecret())
	cases := []struct {
		pass, dev, want string
	}{
		{"good", "dev-1", diagStatusOK},
		{"main-pass", "anything", diagStatusOK},
		{"typo", "dev-1", diagStatusUnknown},
		{"old", "dev-1", diagStatusExpired},
		{"off", "dev-1", diagStatusDeactivated},
		{"full", "dev-1", diagStatusDeviceLimit},
		{"roomy", "new-device", diagStatusOK},
	}
	for i, c := range cases {
		r, _ := clientProbe(t, srv, dkey, diagRequest{Nonce: nonce(10 + i), Time: time.Now().Unix(), PassID: transport.KeyID(c.pass), Device: c.dev})
		if r == nil || r.Status != c.want {
			t.Fatalf("%s: reply %+v, want %s", c.pass, r, c.want)
		}
	}
	entry, _ := srv.svc.Lookup("roomy")
	if got := entry.DeviceIDs; len(got) != 1 {
		t.Fatalf("diagnostics must not bind devices, got %v", got)
	}
}

func TestDiagProbeReplySizeAndLimits(t *testing.T) {
	srv := setupDiagServer(t)
	key, _ := transport.DeriveKey("good")
	r, m := clientProbe(t, srv, key, diagRequest{Nonce: nonce(30), Time: time.Now().Unix(), ReplySize: 1100})
	if r == nil || m != 1100 {
		t.Fatalf("large reply %d bytes, want 1100", m)
	}
	_, m = clientProbe(t, srv, key, diagRequest{Nonce: nonce(31), Time: time.Now().Unix(), ReplySize: 60000})
	if m != diagMaxReply {
		t.Fatalf("reply must be capped at %d, got %d", diagMaxReply, m)
	}
}

func TestDiagProbeRejectsReplayAndStale(t *testing.T) {
	srv := setupDiagServer(t)
	key, _ := transport.DeriveKey("good")
	req := diagRequest{Nonce: nonce(40), Time: time.Now().Unix()}
	if r, _ := clientProbe(t, srv, key, req); r == nil {
		t.Fatal("first probe must be answered")
	}
	if r, _ := clientProbe(t, srv, key, req); r != nil {
		t.Fatal("replayed nonce must be ignored")
	}
	stale := diagRequest{Nonce: nonce(41), Time: time.Now().Add(-time.Hour).Unix()}
	if r, _ := clientProbe(t, srv, key, stale); r != nil {
		t.Fatal("stale probe must be ignored")
	}
}

func TestDiagUnknownKeyStaysSilent(t *testing.T) {
	srv := setupDiagServer(t)
	wrong, _ := transport.DeriveKey("not-on-server")
	if r, _ := clientProbe(t, srv, wrong, diagRequest{Nonce: nonce(50), Time: time.Now().Unix()}); r != nil {
		t.Fatal("server must not answer a key it does not know")
	}
	report := srv.diag.Report()
	if !strings.Contains(report, "Не расшифровано") || !strings.Contains(report, "127.0.0.1") {
		t.Fatalf("auth failure must be in the journal:\n%s", report)
	}
}
