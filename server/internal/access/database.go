package access

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/DesSolo/qwdtt/server/internal/storage"
)

type Database struct {
	MainPassword string             `json:"-"`
	Passwords    map[string]*Entry  `json:"passwords"`
	Devices      map[string]*Device `json:"devices"`
}

func (svc *Service) refreshWrapKeysFromDBLocked() error {
	passwords := make([]string, 0, len(svc.db.Passwords))
	for password, entry := range svc.db.Passwords {
		if !Expired(entry) && !entry.IsDeactivated {
			passwords = append(passwords, password)
		}
	}
	return svc.keys.SetPasswords(svc.db.MainPassword, passwords)
}

func (svc *Service) Reload() error {
	svc.mu.Lock()
	defer svc.mu.Unlock()

	newDB, err := readDatabase(svc.path)
	if err != nil {
		return err
	}
	oldDB := svc.db
	newDB.MainPassword = oldDB.MainPassword

	svc.db = newDB

	// Очищаем истёкшие
	svc.cleanupExpiredPasswordsLocked()

	// Находим удаленные устройства и удаляем их из WireGuard
	for devID, oldDev := range oldDB.Devices {
		if _, exists := svc.db.Devices[devID]; !exists {
			removePeerFromWG(svc.wg, oldDev)
		}
	}

	svc.syncPersistedPeersLocked()
	// Обновляем криптографические WRAP-ключи в памяти
	if err := svc.refreshWrapKeysFromDBLocked(); err != nil {
		return fmt.Errorf("refresh wrap keys: %w", err)
	}

	return nil
}

func readDatabase(path string) (*Database, error) {
	var stored Database
	if err := storage.Read(path, &stored); err != nil {
		return nil, err
	}
	if stored.Passwords == nil {
		stored.Passwords = make(map[string]*Entry)
	}
	if stored.Devices == nil {
		stored.Devices = make(map[string]*Device)
	}
	return &stored, nil
}

func (svc *Service) initDB(dir, mainPass string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	svc.path = filepath.Join(dir, "passwords.json")
	stored, err := readDatabase(svc.path)
	if os.IsNotExist(err) {
		stored = &Database{Passwords: make(map[string]*Entry), Devices: make(map[string]*Device)}
	} else if err != nil {
		return err
	}
	stored.MainPassword = mainPass
	svc.db = stored
	if err := svc.saveDB(); err != nil {
		return err
	}
	return svc.refreshWrapKeysFromDBLocked()
}

// svc.saveDB requires svc.mu once the server starts accepting connections.
func (svc *Service) saveDB() error {
	if err := storage.Write(svc.path, svc.db); err != nil {
		log.Printf("[DB] Ошибка сохранения: %v", err)
		return err
	}
	return nil
}
