package access

import (
	"net"
	"sync"

	"github.com/DesSolo/qwdtt/server/internal/stats"
	"github.com/DesSolo/qwdtt/server/internal/transport"
)

// Peers is the WireGuard control interface used to restore peers and read counters.
type Peers interface {
	IpcGet() (string, error)
	IpcSet(string) error
}

type Service struct {
	mu          sync.Mutex
	path        string
	db          *Database
	keys        *transport.KeyStore
	wg          Peers
	meter       *stats.Meter
	previous    map[string]struct{ rx, tx int64 }
	connections struct {
		sync.Mutex
		items map[string]map[net.Conn]string
	}
}

func Open(dir, owner string, keys *transport.KeyStore, meter *stats.Meter) (*Service, error) {
	svc := &Service{keys: keys, meter: meter, previous: make(map[string]struct{ rx, tx int64 })}
	svc.connections.items = make(map[string]map[net.Conn]string)
	if err := svc.initDB(dir, owner); err != nil {
		return nil, err
	}
	return svc, nil
}

// Attach synchronizes peers before the listeners start.
func (svc *Service) Attach(wg Peers) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.wg = wg
	if svc.cleanupExpiredPasswordsLocked() > 0 {
		svc.saveDB()
	}
	svc.syncPersistedPeersLocked()
}

func (svc *Service) Owner() string {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.db.MainPassword
}

func (svc *Service) Lookup(pass string) (*Entry, bool) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	e := svc.db.Passwords[pass]
	if e == nil {
		return nil, false
	}
	copy := e.snapshot()
	return &copy, true
}

func (svc *Service) List() map[string]*Entry {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.cleanupExpiredPasswordsLocked() > 0 {
		svc.saveDB()
	}
	result := make(map[string]*Entry, len(svc.db.Passwords))
	for pass, e := range svc.db.Passwords {
		if e != nil {
			snapshot := e.snapshot()
			result[pass] = &snapshot
		}
	}
	return result
}

func (svc *Service) DeviceInfo(id string) (Device, bool) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	dev := svc.db.Devices[id]
	if dev == nil {
		return Device{}, false
	}
	return Device{DeviceID: id, IP: dev.IP, UpBytes: dev.UpBytes, DownBytes: dev.DownBytes}, true
}

func (svc *Service) Active(ids []string) int { return svc.meter.Active(ids) }
func (svc *Service) RemoveDevice(id string) error {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if dev := svc.db.Devices[id]; dev != nil {
		removePeerFromWG(svc.wg, dev)
		delete(svc.db.Devices, id)
		for password, entry := range svc.db.Passwords {
			if HasDevice(entry, id) {
				svc.disconnectCredentialDeviceConnections(password, id)
				svc.unbindDevices(entry, id)
			}
		}
		return svc.saveDB()
	}
	return nil
}
