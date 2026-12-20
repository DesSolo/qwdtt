package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPanelTraffic(t *testing.T) {
	oldDB, oldWG, oldRaw := db, lastWGStats, rawDeviceTraffic
	defer func() { db, lastWGStats, rawDeviceTraffic = oldDB, oldWG, oldRaw }()
	lastWGStats = make(map[string]struct{ rx, tx int64 })
	rawDeviceTraffic = make(map[string]*rawTrafficCounter)
	entry := &PasswordEntry{DeviceID: "phone", UpBytes: 1000, DownBytes: 2000}
	idle := &PasswordEntry{}
	db = &Database{
		Passwords: map[string]*PasswordEntry{"first": entry, "second": idle},
		Devices:   map[string]*ClientDevice{"phone": {PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}},
	}
	now := time.Unix(100, 0)
	ipc := "public_key=" + strings.Repeat("0", 64) + "\nrx_bytes=400\ntx_bytes=800\n"
	addRawDownlinkBytes("phone", 200)
	addRawUplinkBytes("phone", 100)
	sampleTrafficLocked(ipc, now.Add(-5*time.Second), now)
	view := toAdminPasswordView("first", entry)
	if view.UpBytes != 1500 || view.DownBytes != 3000 || view.UpBps != 100 || view.DownBps != 200 || view.LastActivity != 100 || idle.LastActivity != 0 {
		t.Fatal("incorrect totals, speed or activity")
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var restored PasswordEntry
	if err := json.Unmarshal(data, &restored); err != nil || restored.LastActivity != 100 || restored.upBps != 0 || restored.downBps != 0 {
		t.Fatal("incorrect persisted stats")
	}
	sampleTrafficLocked(ipc, now, now.Add(5*time.Second))
	if entry.upBps != 0 || entry.downBps != 0 || entry.LastActivity != 100 {
		t.Fatal("idle interval changed activity")
	}
	addRawUplinkBytes("phone", 600)
	sampleTrafficLocked(ipc, now.Add(5*time.Second), now.Add(11*time.Second))
	if entry.upBps != 100 || entry.LastActivity != 111 {
		t.Fatal("raw rate must use elapsed time")
	}
}
