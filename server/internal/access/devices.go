package access

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/DesSolo/qwdtt/server/internal/network"
	"github.com/DesSolo/qwdtt/server/internal/transport"
	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

type Device struct {
	DeviceID  string `json:"device_id"`
	IP        string `json:"ip"`
	PrivKey   string `json:"priv_key"`
	PubKey    string `json:"pub_key"`
	DownBytes int64  `json:"down_bytes"` // скачано устройством
	UpBytes   int64  `json:"up_bytes"`   // отдано устройством
	OwnerID   string `json:"owner_id,omitempty"`
	// RawIP — адрес в raw-IP (без WireGuard) роутере. Пусто у старых записей —
	// назначается лениво при первом подключении в raw-режиме.
	RawIP      string `json:"raw_ip,omitempty"`
	RawOwnerID string `json:"raw_owner_id,omitempty"`
}

func HasDevice(entry *Entry, deviceID string) bool {
	return entry != nil && slices.Contains(entry.BoundIDs(), deviceID)
}

func setDeviceOwner(dev *Device, password string) {
	if dev != nil {
		dev.OwnerID = transport.KeyID(password)
	}
}

func (svc *Service) generatedOwnerEntryLocked(dev *Device, deviceID string) *Entry {
	if dev == nil {
		return nil
	}
	if dev.OwnerID != "" {
		for password, entry := range svc.db.Passwords {
			if transport.KeyID(password) == dev.OwnerID && HasDevice(entry, deviceID) {
				return entry
			}
		}
		return nil
	}
	var ownerPassword string
	var ownerEntry *Entry
	for password, entry := range svc.db.Passwords {
		if !HasDevice(entry, deviceID) {
			continue
		}
		if ownerEntry != nil && password != ownerPassword {
			return nil
		}
		ownerPassword = password
		ownerEntry = entry
	}
	if ownerEntry != nil {
		dev.OwnerID = transport.KeyID(ownerPassword)
	}
	return ownerEntry
}

func (entry *Entry) canConnectAndBind(deviceID string) bool {
	ids := entry.BoundIDs()
	if slices.Contains(ids, deviceID) {
		entry.setDeviceIDs(ids)
		return true
	}
	if len(ids) >= max(1, entry.MaxDevices) {
		return false
	}
	entry.setDeviceIDs(append(ids, deviceID))
	return true
}

// Старые клиенты читают только поле device_id.
func (entry *Entry) setDeviceIDs(ids []string) {
	entry.DeviceIDs = ids
	switch len(ids) {
	case 0:
		entry.DeviceID = ""
	case 1:
		entry.DeviceID = ids[0]
	default:
		entry.DeviceID = "multi"
	}
}

func removePeerFromWG(wgDev Peers, dev *Device) {
	if wgDev == nil || dev == nil || dev.PubKey == "" {
		return
	}
	pubHex, err := wireguard.KeyHex(dev.PubKey)
	if err != nil {
		return
	}
	wgDev.IpcSet(fmt.Sprintf("public_key=%s\nremove=true\n", pubHex))
}

func upsertPeerInWG(wgDev Peers, dev *Device) {
	if wgDev == nil || dev == nil || dev.PubKey == "" || dev.IP == "" {
		return
	}
	pubHex, err := wireguard.KeyHex(dev.PubKey)
	if err != nil {
		return
	}
	wgDev.IpcSet(fmt.Sprintf("public_key=%s\nallowed_ip=%s/32\n", pubHex, dev.IP))
}

func (svc *Service) peerAllowedLocked(id string, dev *Device) bool {
	entry := svc.generatedOwnerEntryLocked(dev, id)
	return entry == nil || (!entry.IsDeactivated && !Expired(entry))
}

func (svc *Service) syncPersistedPeersLocked() {
	count := 0
	for id, dev := range svc.db.Devices {
		if !svc.peerAllowedLocked(id, dev) {
			removePeerFromWG(svc.wg, dev)
			continue
		}
		upsertPeerInWG(svc.wg, dev)
		count++
	}
	if count > 0 {
		log.Printf("[WG] Восстановлено сохранённых устройств: %d", count)
	}
}

// svc.unbindDevices requires svc.mu. An empty target releases all bindings.
func (svc *Service) unbindDevices(entry *Entry, target string) {
	var kept []string
	for _, id := range entry.BoundIDs() {
		if target != "" && target != id {
			kept = append(kept, id)
			continue
		}
		removePeerFromWG(svc.wg, svc.db.Devices[id])
		delete(svc.db.Devices, id)
	}
	entry.setDeviceIDs(kept)
}

func (svc *Service) getNextIP() string {
	return svc.nextAddress(network.WGServerAddr, func(dev *Device) string { return dev.IP })
}

func (svc *Service) getNextRawIP() string {
	return svc.nextAddress(network.RawServerAddr, func(dev *Device) string { return dev.RawIP })
}

func (svc *Service) nextAddress(server string, address func(*Device) string) string {
	used := map[string]bool{server: true}
	for _, dev := range svc.db.Devices {
		used[address(dev)] = true
	}
	prefix := strings.Join(strings.Split(server, ".")[:2], ".")
	for subnet := range 256 {
		for host := 1; host <= 254; host++ {
			ip := fmt.Sprintf("%s.%d.%d", prefix, subnet, host)
			if !used[ip] {
				return ip
			}
		}
	}
	return ""
}
