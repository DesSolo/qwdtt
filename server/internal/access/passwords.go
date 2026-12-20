package access

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"strings"
	"time"
)

type Entry struct {
	LastActivity   int64    `json:"last_activity,omitempty"`
	DownBps, UpBps float64  `json:"-"`               // Байт/с за последний интервал, не сохраняются при перезапуске.
	Label          string   `json:"label,omitempty"` // понятное имя в боте
	DeviceID       string   `json:"device_id"`       // Для обратной совместимости, если нужно
	DeviceIDs      []string `json:"device_ids"`      // Список привязанных deviceID
	MaxDevices     int      `json:"max_devices"`     // Максимальное кол-во устройств (0 или 1 = 1 устройство)
	ExpiresAt      int64    `json:"expires_at"`      // unix timestamp
	DownBytes      int64    `json:"down_bytes"`      // скачано клиентом
	UpBytes        int64    `json:"up_bytes"`        // отдано клиентом
	VkHash         string   `json:"vk_hash,omitempty"`
	Ports          string   `json:"ports,omitempty"` // "dtls,wg,tun"
	IsDeactivated  bool     `json:"is_deactivated,omitempty"`
}

const (
	passChars            = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789"
	generatedPasswordLen = 16
	Limit                = 10
)

func generatePassword() (string, error) {
	b := make([]byte, generatedPasswordLen)
	randomBytes := make([]byte, len(b))
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}
	for i, raw := range randomBytes {
		b[i] = passChars[int(raw)%len(passChars)]
	}
	return string(b), nil
}

func Label(entry *Entry, pass string, index int) string {
	if entry != nil {
		if label := strings.TrimSpace(entry.Label); label != "" {
			return label
		}
	}
	if len(pass) >= 4 {
		return fmt.Sprintf("Доступ …%s", pass[len(pass)-4:])
	}
	return fmt.Sprintf("Доступ #%d", index)
}

func (svc *Service) nextPasswordLabel() string {
	return fmt.Sprintf("Доступ %d", len(svc.db.Passwords)+1)
}

func Expired(entry *Entry) bool {
	if entry == nil {
		return true
	}
	if entry.ExpiresAt == 0 {
		return false // бессрочный
	}
	return time.Now().Unix() > entry.ExpiresAt
}

func (svc *Service) cleanupExpiredPasswordsLocked() int {
	removed := 0
	for p, entry := range svc.db.Passwords {
		if Expired(entry) {
			svc.deleteAccessLocked(p, entry)
			removed++
		}
	}
	return removed
}

func (svc *Service) cleanup() int {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	removed := svc.cleanupExpiredPasswordsLocked()
	if removed > 0 {
		svc.saveDB()
	}
	return removed
}

func (svc *Service) Expire(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if removed := svc.cleanup(); removed > 0 {
				log.Printf("[DB] Удалено истёкших паролей: %d", removed)
			}
		}
	}
}
