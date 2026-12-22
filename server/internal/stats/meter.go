package stats

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

type Meter struct {
	WGQueueDrops                atomic.Uint64
	FromClient, ToClient, Total int64
	Connections                 int32
	activeDevicesMu             sync.Mutex
	activeDevices               map[string]int32
	rawDeviceTrafficMu          sync.Mutex
	rawDeviceTraffic            map[string]*Traffic
}
type Traffic struct{ Up, Down int64 }

func New() *Meter {
	return &Meter{activeDevices: make(map[string]int32), rawDeviceTraffic: make(map[string]*Traffic)}
}

func (m *Meter) Drain() map[string]*Traffic {
	m.rawDeviceTrafficMu.Lock()
	defer m.rawDeviceTrafficMu.Unlock()
	snapshot := m.rawDeviceTraffic
	m.rawDeviceTraffic = make(map[string]*Traffic)
	return snapshot
}

func (m *Meter) Track(id string) func() {
	m.activeDevicesMu.Lock()
	m.activeDevices[id]++
	m.activeDevicesMu.Unlock()
	return func() {
		m.activeDevicesMu.Lock()
		defer m.activeDevicesMu.Unlock()
		m.activeDevices[id]--
		if m.activeDevices[id] <= 0 {
			delete(m.activeDevices, id)
		}
	}
}

func (m *Meter) Active(ids []string) int {
	m.activeDevicesMu.Lock()
	defer m.activeDevicesMu.Unlock()
	count := 0
	for _, id := range ids {
		if m.activeDevices[id] > 0 {
			count++
		}
	}
	return count
}

func (m *Meter) AddUpload(deviceID string, n int64) {
	if deviceID == "" || deviceID == "unknown" {
		return
	}
	m.rawDeviceTrafficMu.Lock()
	c := m.rawDeviceTraffic[deviceID]
	if c == nil {
		c = &Traffic{}
		m.rawDeviceTraffic[deviceID] = c
	}
	c.Up += n
	m.rawDeviceTrafficMu.Unlock()
}

func (m *Meter) AddDownload(deviceID string, n int64) {
	if deviceID == "" || deviceID == "unknown" {
		return
	}
	m.rawDeviceTrafficMu.Lock()
	c := m.rawDeviceTraffic[deviceID]
	if c == nil {
		c = &Traffic{}
		m.rawDeviceTraffic[deviceID] = c
	}
	c.Down += n
	m.rawDeviceTrafficMu.Unlock()
}

func (m *Meter) Run(ctx context.Context, configDir, natType string, sample func(time.Time, time.Time, bool) (int, int)) {
	serverStartTime := time.Now()
	statsFile := filepath.Join(configDir, "server.log")
	previous := serverStartTime
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	saveTicks := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			saveTicks++
			now := time.Now()
			numPasswords, numDevices := sample(previous, now, saveTicks == 12)
			previous = now
			if saveTicks == 12 {
				saveTicks = 0
			}
			// Сохраняем прежний интервал журналирования в 10 секунд.
			if saveTicks%2 != 0 {
				continue
			}

			fromC := atomic.LoadInt64(&m.FromClient)
			toC := atomic.LoadInt64(&m.ToClient)
			active := atomic.LoadInt32(&m.Connections)
			total := atomic.LoadInt64(&m.Total)
			uptime := time.Since(serverStartTime)

			log.Printf("[СТАТ] Активных: %d | Всего: %d | NAT: %s | ↑%.2f МБ | ↓%.2f МБ | Потери в очередях WG: %d",
				active, total, natType,
				float64(fromC)/1024/1024,
				float64(toC)/1024/1024, m.WGQueueDrops.Load(),
			)

			uptimeStr := formatUptime(uptime)
			downGB := float64(toC) / (1024 * 1024 * 1024)
			upGB := float64(fromC) / (1024 * 1024 * 1024)

			statsJSON, _ := json.Marshal(map[string]interface{}{
				"active":    active,
				"total":     total,
				"nat":       natType,
				"uptime":    uptimeStr,
				"down_gb":   fmt.Sprintf("%.2f", downGB),
				"up_gb":     fmt.Sprintf("%.2f", upGB),
				"passwords": numPasswords,
				"devices":   numDevices,
				"timestamp": time.Now().Unix(),
			})
			os.WriteFile(statsFile, statsJSON, 0644)
		}
	}
}

func formatUptime(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dд %dч %dм", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%dч %dм", hours, mins)
	}
	return fmt.Sprintf("%dм", mins)
}
