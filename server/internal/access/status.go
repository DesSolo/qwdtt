package access

import (
	"strings"

	"github.com/DesSolo/qwdtt/server/internal/transport"
)

// ─── Проверка пароля без побочных эффектов ───

// wouldBindDevice — то же решение, что canConnectAndBind, но без записи
// привязки: диагностика не должна занимать слот устройства.
func (entry *Entry) wouldBindDevice(deviceID string) bool {
	return HasDevice(entry, deviceID) || len(entry.BoundIDs()) < max(1, entry.MaxDevices)
}

// svc.diagPasswordStatusLocked — статус пароля для ответа. Под svc.mu.
func (svc *Service) diagPasswordStatusLocked(password, deviceID string) string {
	if password == "" {
		return "unknown"
	}
	if svc.db.MainPassword != "" && password == svc.db.MainPassword {
		return "ok"
	}
	entry, ok := svc.db.Passwords[password]
	if !ok || entry == nil {
		return "unknown"
	}
	if entry.IsDeactivated {
		return "deactivated"
	}
	if Expired(entry) {
		return "expired"
	}
	if deviceID != "" && !entry.wouldBindDevice(deviceID) {
		return "device_limit"
	}
	return "ok"
}

// svc.passwordByKeyIDLocked ищет пароль по transport.KeyID. Под svc.mu.
func (svc *Service) passwordByKeyIDLocked(id string) string {
	id = strings.TrimPrefix(id, "pass:")
	if id == "" {
		return ""
	}
	if svc.db.MainPassword != "" && transport.KeyID(svc.db.MainPassword) == id {
		return svc.db.MainPassword
	}
	for password := range svc.db.Passwords {
		if transport.KeyID(password) == id {
			return password
		}
	}
	return ""
}

func (svc *Service) Status(keyID, deviceID string) string {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.diagPasswordStatusLocked(svc.passwordByKeyIDLocked(keyID), deviceID)
}
