package network

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	WGIfaceName  = "wdtt0"
	WGServerAddr = "10.66.66.1"
	WGServerCIDR = WGServerAddr + "/16"

	WGMTU     = 1280
	Keepalive = 25

	// Raw-IP роутер (без WireGuard) — отдельный TUN/подсеть/NAT, полностью
	// параллельно WG-пути. Подсеть намеренно не пересекается с WGServerCIDR.
	RawIfaceName  = "wdttraw0"
	RawServerAddr = "10.70.66.1"
	RawServerCIDR = RawServerAddr + "/16"
	// Raw-режим не несёт WG data header (~32 байта) — только RTP-obfs (24 байта
	// заголовок с расширениями + 16 байт AEAD tag, крупные пакеты без padding)
	// и TURN ChannelData (4 байта). С MTU=1280 пакет до TURN занимает не больше
	// 1352 байт вместе с IP/UDP — размер, близкий к пакетам настоящего WebRTC.
	// Ниже 1280 нельзя: это минимум для IPv6 и QUIC.
	RawMTU = 1280
)

func RunCmd(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func RunCmdSilent(name string, args ...string) string {
	out, _ := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out))
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func getDefaultInterface() string {
	out := RunCmdSilent("bash", "-c", "ip route show default | awk '/default/ {print $5}' | head -1")
	if out != "" {
		return strings.TrimSpace(out)
	}
	out = RunCmdSilent("bash", "-c", "ip -o link show | awk -F': ' '{print $2}' | grep -v -E 'lo|wg|tun|wdtt' | head -1")
	if out != "" {
		return strings.TrimSpace(out)
	}
	return "eth0"
}

// createRawTUNFile создаёт TUN-интерфейс напрямую через ioctl(TUNSETIFF), в
// обход golang.zx2c4.com/wireguard/tun.CreateTUN. Так надо специально: эта
// библиотека всегда запрашивает IFF_VNET_HDR (для GRO/GSO у настоящего
// WireGuard-устройства), и на современных ядрах он включается — тогда
// Read/Write ожидают virtio_net_hdr перед каждым пакетом. Нам нужны просто
// сырые IP-пакеты без какого-либо заголовка, поэтому TUN создаём сами с
// IFF_TUN|IFF_NO_PI и без IFF_VNET_HDR.
func CreateBasicTUNFile(name string, nonblock bool) (*os.File, error) {
	nfd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}

	ifr, err := unix.NewIfreq(name)
	if err != nil {
		unix.Close(nfd)
		return nil, fmt.Errorf("NewIfreq: %w", err)
	}
	ifr.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	if err := unix.IoctlIfreq(nfd, unix.TUNSETIFF, ifr); err != nil {
		unix.Close(nfd)
		return nil, fmt.Errorf("TUNSETIFF: %w", err)
	}

	if err := unix.SetNonblock(nfd, nonblock); err != nil {
		unix.Close(nfd)
		return nil, fmt.Errorf("SetNonblock: %w", err)
	}

	return os.NewFile(uintptr(nfd), "/dev/net/tun"), nil
}
