package main

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// rawPackets переводит пакетный API netstack в один IP-пакет за вызов диспетчера.
type rawPackets struct{ dev tun.Device }

func (p rawPackets) Read(buf []byte) (int, error) {
	var sizes [1]int
	_, err := p.dev.Read([][]byte{buf}, sizes[:], 0)
	return sizes[0], err
}

func (p rawPackets) Write(buf []byte) (int, error) {
	if _, err := p.dev.Write([][]byte{buf}, 0); err != nil {
		return 0, err
	}
	return len(buf), nil
}

func newRawStack(ip, dnsCSV, mtuStr string) (tun.Device, *netstack.Net, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || addr.IsUnspecified() {
		return nil, nil, fmt.Errorf("[RAW] некорректный IPv4: %q", ip)
	}
	mtu, err := strconv.Atoi(mtuStr)
	if err != nil || mtu < 576 || mtu > readBufSize {
		return nil, nil, fmt.Errorf("[RAW] некорректный MTU: %q", mtuStr)
	}
	var dns []netip.Addr
	for _, s := range strings.Split(dnsCSV, ",") {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || !a.Is4() || a.IsUnspecified() {
			return nil, nil, fmt.Errorf("[RAW] некорректный DNS: %q", s)
		}
		dns = append(dns, a)
	}
	return netstack.CreateNetTUN([]netip.Addr{addr}, dns, mtu)
}
