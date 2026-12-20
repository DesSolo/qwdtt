package access

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/stats"
)

func TestPanelTraffic(t *testing.T) {
	svc := &Service{meter: stats.New(), previous: make(map[string]struct{ rx, tx int64 })}
	entry := &Entry{DeviceID: "phone", UpBytes: 1000, DownBytes: 2000}
	idle := &Entry{}
	svc.db = &Database{
		Passwords: map[string]*Entry{"first": entry, "second": idle},
		Devices:   map[string]*Device{"phone": {PubKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}},
	}
	now := time.Unix(100, 0)
	ipc := "public_key=" + strings.Repeat("0", 64) + "\nrx_bytes=400\ntx_bytes=800\n"
	svc.meter.AddDownload("phone", 200)
	svc.meter.AddUpload("phone", 100)
	svc.sampleTrafficLocked(ipc, now.Add(-5*time.Second), now)
	view := entry
	if view.UpBytes != 1500 || view.DownBytes != 3000 || view.UpBps != 100 || view.DownBps != 200 || view.LastActivity != 100 || idle.LastActivity != 0 {
		t.Fatal("incorrect totals, speed or activity")
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var restored Entry
	if err := json.Unmarshal(data, &restored); err != nil || restored.LastActivity != 100 || restored.UpBps != 0 || restored.DownBps != 0 {
		t.Fatal("incorrect persisted stats")
	}
	svc.sampleTrafficLocked(ipc, now, now.Add(5*time.Second))
	if entry.UpBps != 0 || entry.DownBps != 0 || entry.LastActivity != 100 {
		t.Fatal("idle interval changed activity")
	}
	svc.meter.AddUpload("phone", 600)
	svc.sampleTrafficLocked(ipc, now.Add(5*time.Second), now.Add(11*time.Second))
	if entry.UpBps != 100 || entry.LastActivity != 111 {
		t.Fatal("raw rate must use elapsed time")
	}
}
