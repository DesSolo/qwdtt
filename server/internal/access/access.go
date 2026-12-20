package access

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

var (
	ErrMissing = errors.New("password not found")
	ErrLimit   = fmt.Errorf("password limit reached (max %d)", Limit)
	ErrSave    = errors.New("persistence failed")
)

func (e *Entry) BoundIDs() []string {
	if len(e.DeviceIDs) == 0 && e.DeviceID != "" && e.DeviceID != "multi" {
		return []string{e.DeviceID}
	}
	return e.DeviceIDs
}

// snapshot copies the only slice before releasing svc.mu.
func (e *Entry) snapshot() Entry {
	snapshot := *e
	snapshot.DeviceIDs = slices.Clone(e.DeviceIDs)
	return snapshot
}

func (svc *Service) Create(entry Entry) (string, Entry, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.cleanupExpiredPasswordsLocked() > 0 {
		if err := svc.saveDB(); err != nil {
			return "", Entry{}, ErrSave
		}
	}
	if len(svc.db.Passwords) >= Limit {
		return "", Entry{}, ErrLimit
	}
	if entry.Label == "" {
		entry.Label = svc.nextPasswordLabel()
	}
	for range 10 {
		pass, err := generatePassword()
		if err != nil {
			return "", Entry{}, err
		}
		if _, exists := svc.db.Passwords[pass]; exists || pass == svc.db.MainPassword {
			continue
		}
		if err := svc.keys.AddPassword(pass); err != nil {
			return "", Entry{}, err
		}
		stored := entry.snapshot()
		svc.db.Passwords[pass] = &stored
		if err := svc.saveDB(); err != nil {
			return "", Entry{}, ErrSave
		}
		return pass, entry.snapshot(), nil
	}
	return "", Entry{}, errors.New("failed to generate a unique password")
}

type Change func(string) (Entry, error)

func (svc *Service) apply(pass string, change func(string, *Entry) error) (Entry, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	entry := svc.db.Passwords[pass]
	if entry == nil {
		return Entry{}, ErrMissing
	}
	if err := change(pass, entry); err != nil {
		return Entry{}, err
	}
	if err := svc.saveDB(); err != nil {
		return Entry{}, ErrSave
	}
	return entry.snapshot(), nil
}

func (svc *Service) Deactivate(pass string) (Entry, error) {
	return svc.apply(pass, func(pass string, entry *Entry) error {
		entry.IsDeactivated = true
		svc.disconnectCredentialConnections(pass)
		svc.keys.RemovePassword(pass)
		for _, id := range entry.BoundIDs() {
			removePeerFromWG(svc.wg, svc.db.Devices[id])
		}
		return nil
	})
}

func (svc *Service) Activate(pass string) (Entry, error) {
	return svc.apply(pass, func(pass string, entry *Entry) error {
		if err := svc.keys.AddPassword(pass); err != nil {
			return err
		}
		entry.IsDeactivated = false
		return nil
	})
}

func (svc *Service) Delete(pass string) (Entry, error) {
	return svc.apply(pass, func(pass string, entry *Entry) error {
		svc.deleteAccessLocked(pass, entry)
		return nil
	})
}

func (svc *Service) deleteAccessLocked(pass string, entry *Entry) {
	svc.disconnectCredentialConnections(pass)
	svc.keys.RemovePassword(pass)
	if entry != nil {
		for _, id := range entry.BoundIDs() {
			removePeerFromWG(svc.wg, svc.db.Devices[id])
			delete(svc.db.Devices, id)
		}
	}
	delete(svc.db.Passwords, pass)
}

// Unbind releases one device, or all bindings if the device ID is empty.
func (svc *Service) Unbind(deviceID string) Change {
	return func(pass string) (Entry, error) {
		return svc.unbind(pass, deviceID, false)
	}
}

func (svc *Service) UnbindActive(pass, deviceID string) error {
	_, err := svc.unbind(pass, deviceID, true)
	return err
}

func (svc *Service) unbind(pass, deviceID string, activeOnly bool) (Entry, error) {
	return svc.apply(pass, func(pass string, entry *Entry) error {
		if activeOnly && (Expired(entry) || entry.IsDeactivated) {
			return ErrMissing
		}
		svc.disconnectCredentialDeviceConnections(pass, deviceID)
		svc.unbindDevices(entry, deviceID)
		return nil
	})
}

type Update struct {
	Label, VKHash    *string
	Days, MaxDevices int
}

func (svc *Service) Update(pass string, patch Update) (Entry, error) {
	return svc.apply(pass, func(_ string, e *Entry) error {
		if patch.Label != nil {
			e.Label = *patch.Label
		}
		if patch.VKHash != nil {
			e.VkHash = *patch.VKHash
		}
		if patch.Days > 0 {
			e.ExpiresAt = ExpiresIn(patch.Days)
		}
		if patch.MaxDevices > 0 {
			e.MaxDevices = patch.MaxDevices
		}
		return nil
	})
}

func ExpiresIn(days int) int64 {
	return time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()
}
