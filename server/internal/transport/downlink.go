package transport

import "time"

const DownlinkMaxDwell = 15 * time.Millisecond

// DownlinkChunkSize повторяет пороги клиентского chunkSizeFor.
func DownlinkChunkSize(pktSize int) int {
	switch {
	case pktSize > 1100:
		return 64
	case pktSize >= 701:
		return 24
	case pktSize >= 301:
		return 8
	case pktSize >= 101:
		return 3
	default:
		return 1
	}
}
