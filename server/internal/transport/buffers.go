package transport

import "sync"

// ==================== Пул буферов ====================

var bufPool = sync.Pool{
	New: func() interface{} {
		b := make([]byte, 1600)
		return &b
	},
}

func GetBuf() *[]byte  { return bufPool.Get().(*[]byte) }
func PutBuf(b *[]byte) { bufPool.Put(b) }
