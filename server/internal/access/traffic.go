package access

import (
	"fmt"
	"strings"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

func (svc *Service) flushRawDeviceTrafficLocked(now time.Time) {
	snapshot := svc.meter.Drain()
	for deviceID, c := range snapshot {
		if c.Up == 0 && c.Down == 0 {
			continue
		}
		if dev, ok := svc.db.Devices[deviceID]; ok {
			dev.UpBytes += c.Up
			dev.DownBytes += c.Down
			if entry := svc.generatedOwnerEntryLocked(dev, deviceID); entry != nil {
				entry.LastActivity = now.Unix()
				entry.UpBytes += c.Up
				entry.DownBytes += c.Down
			}
		}
	}
}

// Один интервал для обоих режимов, независимо от числа открытых панелей.
func (svc *Service) sampleTrafficLocked(ipcOut string, previous, now time.Time) {
	seconds := now.Sub(previous).Seconds()
	if seconds <= 0 {
		return
	}
	type totals struct{ down, up int64 }
	before := make(map[*Entry]totals, len(svc.db.Passwords))
	for _, entry := range svc.db.Passwords {
		if entry != nil {
			before[entry] = totals{entry.DownBytes, entry.UpBytes}
		}
	}
	svc.updateTrafficFromWGLocked(ipcOut, now)
	svc.flushRawDeviceTrafficLocked(now)
	for entry, old := range before {
		entry.DownBps = float64(entry.DownBytes-old.down) / seconds
		entry.UpBps = float64(entry.UpBytes-old.up) / seconds
	}
}

func (svc *Service) updateTrafficFromWGLocked(ipcOut string, now time.Time) {
	var currentPub string
	var rx, tx int64

	processPeer := func(pub string, currentRx, currentTx int64) {
		if pub == "" {
			return
		}
		last := svc.previous[pub]
		deltaRx := currentRx - last.rx
		deltaTx := currentTx - last.tx
		if deltaRx < 0 || deltaTx < 0 {
			deltaRx = currentRx
			deltaTx = currentTx
		}
		svc.previous[pub] = struct{ rx, tx int64 }{currentRx, currentTx}

		if deltaRx == 0 && deltaTx == 0 {
			return
		}

		var targetDevID string
		for devID, dev := range svc.db.Devices {
			h, _ := wireguard.KeyHex(dev.PubKey)
			if h == pub {
				targetDevID = devID
				dev.UpBytes += deltaRx
				dev.DownBytes += deltaTx
				break
			}
		}

		if targetDevID == "" {
			return
		}

		dev := svc.db.Devices[targetDevID]
		entry := svc.generatedOwnerEntryLocked(dev, targetDevID)
		if entry != nil {
			entry.LastActivity = now.Unix()
			entry.UpBytes += deltaRx
			entry.DownBytes += deltaTx
		}

	}

	for _, line := range strings.Split(ipcOut, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "public_key=") {
			processPeer(currentPub, rx, tx)
			currentPub = strings.TrimPrefix(line, "public_key=")
			rx, tx = 0, 0
		} else if strings.HasPrefix(line, "rx_bytes=") {
			fmt.Sscanf(line, "rx_bytes=%d", &rx)
		} else if strings.HasPrefix(line, "tx_bytes=") {
			fmt.Sscanf(line, "tx_bytes=%d", &tx)
		}
	}
	processPeer(currentPub, rx, tx)
}

func (svc *Service) Sample(previous, now time.Time, save bool) (int, int) {
	var ipc string
	if svc.wg != nil {
		ipc, _ = svc.wg.IpcGet()
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.sampleTrafficLocked(ipc, previous, now)
	if save {
		svc.saveDB()
	}
	return len(svc.db.Passwords), len(svc.db.Devices)
}

func (svc *Service) Flush() {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.flushRawDeviceTrafficLocked(time.Now())
	svc.saveDB()
}
