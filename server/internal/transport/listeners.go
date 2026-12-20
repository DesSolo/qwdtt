package transport

import (
	"fmt"
	"net"

	"github.com/pion/dtls/v3"
	"github.com/pion/dtls/v3/pkg/crypto/selfsign"
	dtlsnet "github.com/pion/dtls/v3/pkg/net"
)

func ListenDTLS(address string, serverWrapKeys *KeyStore, probes Probes) (net.Listener, error) {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, err
	}
	cert, err := selfsign.GenerateSelfSigned()
	if err != nil {
		return nil, err
	}
	packets, err := ListenWrapped("dtls", addr, serverWrapKeys, probes)
	if err != nil {
		return nil, err
	}
	listener, err := dtls.NewListenerWithOptions(packets,
		dtls.WithCertificates(cert),
		dtls.WithExtendedMasterSecret(dtls.RequireExtendedMasterSecret),
		dtls.WithCipherSuites(dtls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256),
		dtls.WithConnectionIDGenerator(dtls.RandomCIDGenerator(8)),
		dtls.WithMTU(1100))
	if err != nil {
		packets.Close()
		return nil, err
	}
	return listener, nil
}

type packetListener struct{ dtlsnet.PacketListener }

func (l packetListener) Accept() (net.Conn, error) {
	pc, remote, err := l.PacketListener.Accept()
	if err != nil {
		return nil, err
	}
	return &directConn{pc: pc, addr: remote}, nil
}

func ListenPackets(name, address string, serverWrapKeys *KeyStore, probes Probes) (net.Listener, error) {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	packets, err := ListenWrapped(name, addr, serverWrapKeys, probes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return packetListener{packets}, nil
}
