package access

import (
	"net"
	"strings"
	"time"

	"github.com/DesSolo/qwdtt/server/internal/transport"
	"github.com/DesSolo/qwdtt/server/internal/wireguard"
)

type Hello struct {
	DeviceID  string
	password  string
	port      string
	Configure bool
}

func parseHello(packet, configCommand string) (Hello, bool) {
	command, payload, ok := strings.Cut(packet, ":")
	if !ok || (command != "AUTH" && command != configCommand) {
		return Hello{}, false
	}
	parts := strings.Split(strings.TrimSpace(payload), "|")
	hello := Hello{Configure: command == configCommand}
	if command == "GETCONF" {
		hello.port = parts[0]
		parts = parts[1:]
	}
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return Hello{}, false
	}
	hello.DeviceID, hello.password = parts[0], parts[1]
	return hello, true
}

// Только GETCONF и GETCONF_RAW могут привязать новое устройство.
// AUTH используется дополнительными соединениями того же клиента.
func (h Hello) authorizeLocked(svc *Service) string {
	if h.password != "" && h.password == svc.db.MainPassword {
		return ""
	}
	entry := svc.db.Passwords[h.password]
	if !h.Configure {
		if Expired(entry) || entry.IsDeactivated || !HasDevice(entry, h.DeviceID) {
			return "DENIED:device_mismatch"
		}
		return ""
	}
	switch {
	case entry == nil:
		return "DENIED:wrong_password"
	case Expired(entry):
		return "DENIED:expired"
	case entry.IsDeactivated:
		return "DENIED:deactivated"
	case !entry.canConnectAndBind(h.DeviceID):
		return "DENIED:device_mismatch"
	default:
		return ""
	}
}

func (svc *Service) ReadHello(conn net.Conn, configCommand string) (Hello, bool) {
	buf := transport.GetBuf()
	defer transport.PutBuf(buf)
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return Hello{}, false
	}
	n, err := conn.Read(*buf)
	if err != nil {
		return Hello{}, false
	}
	conn.SetReadDeadline(time.Time{})
	hello, ok := parseHello(string((*buf)[:n]), configCommand)
	if !ok || !svc.keys.CredentialMatches(conn, hello.password) {
		conn.Write([]byte("DENIED:wrong_password"))
		return Hello{}, false
	}
	return hello, true
}

// Проверка доступа и регистрация соединения атомарны относительно блокировки.
// Ответ клиенту отправляем после освобождения svc.mu.
func (h Hello) start(svc *Service, conn net.Conn, prepare func() string) (string, func(), bool) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if denial := h.authorizeLocked(svc); denial != "" {
		return denial, nil, false
	}
	var result string
	if prepare != nil {
		result = prepare()
		if result == "" {
			return "NOCONF", nil, false
		}
	}
	return result, svc.TrackConnection(h.password, h.DeviceID, conn), true
}

func (h Hello) wireGuardConfigLocked(svc *Service, keys *wireguard.Keys, dns string) string {
	dev := svc.db.Devices[h.DeviceID]
	if dev == nil {
		dev = &Device{DeviceID: h.DeviceID}
	}
	if dev.IP == "" {
		dev.IP = svc.getNextIP()
	}
	if dev.IP == "" {
		return ""
	}
	// При переходе с RAW устройство уже существует, но ключей у него ещё нет.
	if dev.PrivKey == "" || dev.PubKey == "" {
		priv, pub, err := wireguard.GenerateKeyPair()
		if err != nil {
			return ""
		}
		dev.PrivKey, dev.PubKey = priv, pub
	}
	setDeviceOwner(dev, h.password)
	svc.db.Devices[h.DeviceID] = dev
	if err := svc.saveDB(); err != nil {
		return ""
	}
	upsertPeerInWG(svc.wg, dev)
	return wireguard.ClientConfig(keys.ServerPublic, dev.PrivKey, dev.IP, h.port, dns)
}

func (h Hello) rawAddressLocked(svc *Service) string {
	dev := svc.db.Devices[h.DeviceID]
	if dev == nil {
		if !h.Configure {
			return ""
		}
		dev = &Device{DeviceID: h.DeviceID, IP: svc.getNextIP()}
		svc.db.Devices[h.DeviceID] = dev
	}
	changed := dev.RawIP == "" || dev.RawOwnerID != transport.KeyID(h.password)
	if dev.RawIP == "" {
		dev.RawIP = svc.getNextRawIP()
	}
	setDeviceOwner(dev, h.password)
	dev.RawOwnerID = dev.OwnerID
	if changed || h.Configure {
		if err := svc.saveDB(); err != nil {
			return ""
		}
	}
	return dev.RawIP
}

func (svc *Service) StartRaw(conn net.Conn, h Hello) (string, func(), bool) {
	return h.start(svc, conn, func() string { return h.rawAddressLocked(svc) })
}

func (svc *Service) StartWG(conn net.Conn, h Hello, keys *wireguard.Keys, dns string) (string, func(), bool) {
	var prepare func() string
	if h.Configure {
		prepare = func() string { return h.wireGuardConfigLocked(svc, keys, dns) }
	}
	return h.start(svc, conn, prepare)
}
