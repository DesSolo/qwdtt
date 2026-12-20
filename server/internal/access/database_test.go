package access

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/storage"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

func TestDatabaseRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "passwords.json")
	original := &Database{MainPassword: "not-on-disk", Passwords: map[string]*Entry{
		"user": {DeviceID: "old", MaxDevices: 2, IsDeactivated: true, LastActivity: 42},
	}}
	if err := storage.Write(path, original); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal("unexpected file permissions")
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(original.MainPassword)) {
		t.Fatal("database must omit owner password")
	}
	loaded, err := readDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	entry := loaded.Passwords["user"]
	if loaded.Devices == nil || entry == nil || !entry.IsDeactivated || entry.LastActivity != 42 {
		t.Fatal("access did not survive reload")
	}
	if !entry.canConnectAndBind("new") || entry.DeviceID != "multi" || entry.canConnectAndBind("third") {
		t.Fatal("legacy binding lost")
	}
}

func TestMalformedDatabaseRemainsIntact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "passwords.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "owner", transport.NewKeyStore(), stats.New()); err == nil {
		t.Fatal("accepted corrupt database")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatal("overwrote corrupt file")
	}
}
