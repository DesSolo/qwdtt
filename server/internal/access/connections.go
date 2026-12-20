package access

import (
	"net"

	"github.com/DesSolo/qwdtt/server/internal/transport"
)

func (svc *Service) TrackConnection(password, deviceID string, conn net.Conn) func() {
	ownerID := transport.KeyID(password)
	svc.connections.Lock()
	connections := svc.connections.items[ownerID]
	if connections == nil {
		connections = make(map[net.Conn]string)
		svc.connections.items[ownerID] = connections
	}
	connections[conn] = deviceID
	svc.connections.Unlock()
	return func() {
		svc.connections.Lock()
		if _, tracked := connections[conn]; !tracked {
			svc.connections.Unlock()
			return
		}
		delete(connections, conn)
		if len(connections) == 0 {
			delete(svc.connections.items, ownerID)
		}
		svc.connections.Unlock()
	}
}

func (svc *Service) disconnectCredentialConnections(password string) {
	svc.disconnectCredentialDeviceConnections(password, "")
}

func (svc *Service) disconnectCredentialDeviceConnections(password, deviceID string) {
	ownerID := transport.KeyID(password)
	svc.connections.Lock()
	connections := svc.connections.items[ownerID]
	list := make([]net.Conn, 0, len(connections))
	for conn, activeDeviceID := range connections {
		if deviceID != "" && activeDeviceID != deviceID {
			continue
		}
		list = append(list, conn)
		delete(connections, conn)
	}
	if len(connections) == 0 {
		delete(svc.connections.items, ownerID)
	}
	svc.connections.Unlock()
	for _, conn := range list {
		conn.Close()
	}
}
