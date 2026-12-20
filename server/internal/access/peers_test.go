package access

import (
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/storage"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

type fakePeers struct{ commands []string }

func (p *fakePeers) IpcGet() (string, error) { return "", nil }
func (p *fakePeers) IpcSet(cmd string) error { p.commands = append(p.commands, cmd); return nil }

func TestBlockedPeerNotRestored(t *testing.T) {
	dir := t.TempDir()
	fixture := Database{Passwords: map[string]*Entry{"pass": {DeviceID: "phone", IsDeactivated: true}},
		Devices: map[string]*Device{"phone": {IP: "10.66.0.1", PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}}}
	if err := storage.Write(filepath.Join(dir, "passwords.json"), fixture); err != nil {
		t.Fatal(err)
	}
	svc, err := Open(dir, "owner", transport.NewKeyStore(), stats.New())
	if err != nil {
		t.Fatal(err)
	}
	peers := &fakePeers{}
	svc.Attach(peers)
	if len(peers.commands) != 1 || !strings.Contains(peers.commands[0], "remove=true") {
		t.Fatal("restored blocked peer")
	}
	if _, err := svc.Activate("pass"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reload(); err != nil {
		t.Fatal(err)
	}
	if len(peers.commands) != 2 || !strings.Contains(peers.commands[1], "allowed_ip=10.66.0.1/32") {
		t.Fatal("did not restore active peer")
	}
}
