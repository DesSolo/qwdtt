package transport

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	dtlsnet "github.com/pion/dtls/v3/pkg/net"
	pionudp "github.com/pion/transport/v4/udp"
	"golang.org/x/crypto/chacha20poly1305"
)

// ==================== RTP Обфускация ====================

type ObfsConfig struct {
	SSRC        uint32
	PayloadType uint8
	PaddingMax  int
}

var aeadCache sync.Map
var ErrDiagnosticProbe = errors.New("wrap: diagnostic probe answered")

type Probes interface {
	TryKey(net.PacketConn, string, []byte, []byte, net.Addr) bool
	Answer(net.PacketConn, string, []byte, []byte, []byte, string, net.Addr) bool
	NoteAuthFailure(string, net.Addr)
}

func getAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeyLen {
		return nil, fmt.Errorf("obfs: key must be %d bytes", KeyLen)
	}
	keyStr := string(key)
	if val, ok := aeadCache.Load(keyStr); ok {
		return val.(cipher.AEAD), nil
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	aeadCache.Store(keyStr, aead)
	return aead, nil
}

func evictAEAD(key []byte) {
	if len(key) == KeyLen {
		aeadCache.Delete(string(key))
	}
}

func NewObfsConfig(mode string) (*ObfsConfig, error) {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return nil, err
	}
	pt := uint8(111)
	pad := 24
	if strings.EqualFold(strings.TrimSpace(mode), "video") {
		pt = 96
		pad = 60
	}
	return &ObfsConfig{
		SSRC:        binary.BigEndian.Uint32(buf[:]),
		PayloadType: pt,
		PaddingMax:  pad,
	}, nil
}

// WrapPacket упаковывает payload в RTP-obfs кадр. dst переиспользуется
// как выходной буфер, если его вместимости хватает (передайте nil, чтобы
// всегда аллоцировать новый — используется клиентской стороной go_client,
// отдельным модулем, где эта функция не переиспользуется построчно).
func WrapPacket(key, payload []byte, cfg *ObfsConfig, state *ObfsState, dst []byte) ([]byte, error) {
	if len(key) != KeyLen {
		return nil, fmt.Errorf("obfs: key must be %d bytes (got %d)", KeyLen, len(key))
	}
	if len(payload) == 0 {
		return nil, errors.New("obfs: empty payload")
	}
	f, err := state.next(cfg, len(payload))
	if err != nil {
		return nil, err
	}
	nonce := obfsBuildNonce(f.ssrc, f.seq, f.ts)

	padTotal, err := obfsShape(cfg, &f, len(payload))
	if err != nil {
		return nil, fmt.Errorf("obfs: padding random: %w", err)
	}
	headerLen := rtpHeaderLenLegacy
	if f.ext {
		headerLen = rtpHeaderLenFull
	}
	outLen := headerLen + len(payload) + chacha20poly1305.Overhead + padTotal
	out := dst
	if cap(out) < outLen {
		out = make([]byte, outLen)
	} else {
		out = out[:outLen]
	}

	putRTPHeader(out, f, padTotal > 0)

	aead, err := getAEAD(key)
	if err != nil {
		return nil, fmt.Errorf("obfs: cipher init: %w", err)
	}
	sealed := aead.Seal(out[headerLen:headerLen], nonce, payload, out[:headerLen])
	padStart := headerLen + len(sealed)
	if padTotal > 1 {
		if _, err := rand.Read(out[padStart : padStart+padTotal-1]); err != nil {
			return nil, fmt.Errorf("obfs: padding bytes: %w", err)
		}
	}
	if padTotal > 0 {
		out[outLen-1] = byte(padTotal)
	}
	return out, nil
}

func UnwrapPacket(key, wire, dst []byte) (int, error) {
	if len(key) != KeyLen {
		return 0, fmt.Errorf("obfs: key must be %d bytes (got %d)", KeyLen, len(key))
	}
	if len(wire) < rtpHeaderLenLegacy+1 {
		return 0, errors.New("obfs: packet too short")
	}
	if (wire[0] >> 6) != 2 {
		return 0, errors.New("obfs: not RTP v2")
	}
	headerLen, err := rtpHeaderLength(wire)
	if err != nil {
		return 0, err
	}
	if len(wire) < headerLen+1 {
		return 0, errors.New("obfs: packet too short for declared extension")
	}
	seq := binary.BigEndian.Uint16(wire[2:4])
	ts := binary.BigEndian.Uint32(wire[4:8])
	ssrc := binary.BigEndian.Uint32(wire[8:12])

	payloadEnd := len(wire)
	if wire[0]&0x20 != 0 {
		padLen := int(wire[len(wire)-1])
		if padLen == 0 || padLen > payloadEnd-headerLen {
			return 0, fmt.Errorf("obfs: invalid padding length %d", padLen)
		}
		payloadEnd -= padLen
	}
	ciphertextLen := payloadEnd - headerLen
	if ciphertextLen <= chacha20poly1305.Overhead {
		return 0, errors.New("obfs: no payload")
	}
	if ciphertextLen-chacha20poly1305.Overhead > len(dst) {
		return 0, errors.New("obfs: dst buffer too small")
	}
	nonce := obfsBuildNonce(ssrc, seq, ts)
	aead, err := getAEAD(key)
	if err != nil {
		return 0, fmt.Errorf("obfs: cipher init: %w", err)
	}
	plain, err := aead.Open(dst[:0], nonce, wire[headerLen:payloadEnd], wire[:headerLen])
	if err != nil {
		return 0, fmt.Errorf("obfs: auth: %w", err)
	}
	return len(plain), nil
}

func obfsIsRTPPacket(wire []byte) bool {
	if len(wire) < rtpHeaderLenLegacy+1 {
		return false
	}
	if (wire[0] >> 6) != 2 {
		return false
	}
	pt := wire[1] & 0x7F
	return pt == 111 || pt == 96
}

// socketBufSize — размер SO_RCVBUF/SO_SNDBUF на общем UDP-сокете листенера.
// Без явной установки сокет сидит на дефолте ядра (обычно ~212KB), хотя
// net.core.rmem_max/wmem_max уже подняты sysctl'ом (см. enableBBR). При
// сотнях одновременных клиентов на одном сокете дефолтный буфер — источник
// молчаливых ENOBUFS-дропов под всплеском нагрузки.
const socketBufSize = 8 * 1024 * 1024

// ListenWrapped поднимает UDP-листенер с RTP-obfs. name — "dtls", "direct"
// или "raw": попадает в ответы на диагностические пробы и в журнал.
func ListenWrapped(name string, addr *net.UDPAddr, keys *KeyStore, probes Probes) (dtlsnet.PacketListener, error) {
	if keys == nil || keys.Count() == 0 {
		return nil, errors.New("wrap: no active keys")
	}
	lc := pionudp.ListenConfig{ReadBufferSize: socketBufSize, WriteBufferSize: socketBufSize}
	inner, err := lc.Listen("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("wrap: udp listen: %w", err)
	}
	return &wrapPacketListener{
		inner: dtlsnet.PacketListenerFromListener(inner), probes: probes,
		keys: keys,
		name: name,
	}, nil
}

type wrapPacketListener struct {
	probes Probes
	inner  dtlsnet.PacketListener
	keys   *KeyStore
	name   string
}

func (l *wrapPacketListener) Accept() (net.PacketConn, net.Addr, error) {
	pc, addr, err := l.inner.Accept()
	if err != nil {
		return pc, addr, err
	}
	return &wrapPacketConn{inner: pc, probes: l.probes, keys: l.keys, listener: l.name}, addr, nil
}

func (l *wrapPacketListener) Close() error   { return l.inner.Close() }
func (l *wrapPacketListener) Addr() net.Addr { return l.inner.Addr() }

type wrapPacketConn struct {
	probes Probes
	// Состояние сессии меняется при выборе ключа и закрытии соединения.
	mu        sync.Mutex
	closed    bool
	inner     net.PacketConn
	keys      *KeyStore
	listener  string // dtls / direct / raw — см. ListenWrapped
	key       []byte
	keyID     string
	bindingID string
	selected  int32
	authLog   int32
	obfsCfg   *ObfsConfig
	obfsWrite *ObfsState
	replay    replayWindow
	peerExt   int32
	peerDual  int32
}

func wrapConnectionBindingID(local, remote net.Addr) string {
	if local == nil || remote == nil {
		return ""
	}
	return local.String() + "|" + remote.String()
}

func (keys *KeyStore) CredentialMatches(conn net.Conn, password string) bool {
	if conn == nil || password == "" {
		return false
	}
	id := wrapConnectionBindingID(conn.LocalAddr(), conn.RemoteAddr())
	value, ok := keys.bindings.Load(id)
	return ok && value == "pass:"+KeyID(password)
}

// wrapReadBufPool — промежуточный буфер под RTP-заголовок+AEAD-тег+padding
// поверх p (см. ReadFrom ниже). Раньше аллоцировался заново на КАЖДЫЙ входящий
// пакет — при сотнях клиентов и тысячах pps это заметное GC-давление в
// downlink-пути. p приходит из bufPool (1600 байт, см. handleConn/raw.Router.Handle),
// поэтому 1700 с запасом хватает под len(p)+80.
var wrapReadBufPool = sync.Pool{
	New: func() interface{} {
		b := make([]byte, 1800)
		return &b
	},
}

func (c *wrapPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufPtr := wrapReadBufPool.Get().(*[]byte)
	defer wrapReadBufPool.Put(bufPtr)
	need := len(p) + 128
	if cap(*bufPtr) < need {
		*bufPtr = make([]byte, need)
	}
	buf := (*bufPtr)[:need]
	n, addr, err := c.inner.ReadFrom(buf)
	if err != nil {
		return 0, addr, err
	}
	raw := buf[:n]

	if atomic.LoadInt32(&c.selected) == 0 {
		key, keyID, m, uErr := c.keys.Unwrap(raw, p)
		if uErr != nil {
			// Проба ключом диагностики сервера (см. netdiag.go): отвечаем и
			// закрываем соединение, сессию по этому ключу не открываем.
			if c.probes != nil && c.probes.TryKey(c.inner, c.listener, raw, p, addr) {
				return 0, addr, ErrDiagnosticProbe
			}
			if c.probes != nil && obfsIsRTPPacket(raw) {
				c.probes.NoteAuthFailure(c.listener, addr)
			}
			if atomic.CompareAndSwapInt32(&c.authLog, 0, 1) {
				log.Printf("[WRAP] Отказ: RTP AEAD auth failed from %s (keys=%d)", addr.String(), c.keys.Count())
			}
			return 0, addr, uErr
		}
		if c.probes != nil && c.probes.Answer(c.inner, c.listener, raw, p[:m], key, keyID, addr) {
			zeroBytes(key)
			return 0, addr, ErrDiagnosticProbe
		}
		cfg, cfgErr := NewObfsConfig("audio")
		if cfgErr != nil {
			return 0, addr, fmt.Errorf("wrap: random config: %w", cfgErr)
		}
		writeState, stateErr := NewObfsState()
		if stateErr != nil {
			return 0, addr, fmt.Errorf("wrap: random state: %w", stateErr)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return 0, addr, net.ErrClosed
		}
		c.key = append([]byte(nil), key...)
		c.keyID = keyID
		c.bindingID = wrapConnectionBindingID(c.LocalAddr(), addr)
		c.keys.bindings.Store(c.bindingID, keyID)
		c.obfsCfg = cfg
		if len(raw) > 1 {
			c.obfsCfg.PayloadType = raw[1] & 0x7F
			if c.obfsCfg.PayloadType == 96 {
				c.obfsCfg.PaddingMax = 60
			}
		}
		writeState.AnnounceDual()
		c.obfsWrite = writeState
		atomic.StoreInt32(&c.selected, 1)
		if !c.replay.accept(c.key, raw) {
			return 0, addr, errors.New("wrap: replay")
		}
		c.notePeerExtension(raw)
		if atomic.CompareAndSwapInt32(&c.authLog, 0, 1) {
			log.Printf("[WRAP] OK: ключ выбран для %s (keys=%d)", addr.String(), c.keys.Count())
		}
		return m, addr, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, addr, net.ErrClosed
	}
	m, uErr := UnwrapPacket(c.key, raw, p)
	if uErr != nil {
		// Если расшифровка старым ключом провалилась — возможно, пароль обновился!
		// Пробуем пере-верифицировать пакет по всем активным ключам
		key, keyID, m2, uErr2 := c.keys.Unwrap(raw, p)
		if uErr2 == nil {
			if !bytes.Equal(key, c.key) {
				c.replay = replayWindow{}
				atomic.StoreInt32(&c.peerDual, 0)
			}
			if !c.replay.accept(key, raw) {
				return 0, addr, errors.New("wrap: replay")
			}
			cfg, cfgErr := NewObfsConfig("audio")
			if cfgErr != nil {
				return 0, addr, fmt.Errorf("wrap: random config: %w", cfgErr)
			}
			writeState, stateErr := NewObfsState()
			if stateErr != nil {
				return 0, addr, fmt.Errorf("wrap: random state: %w", stateErr)
			}
			c.key = append([]byte(nil), key...) // На лету обновляем ключ сессии!
			c.keyID = keyID
			c.bindingID = wrapConnectionBindingID(c.LocalAddr(), addr)
			c.keys.bindings.Store(c.bindingID, keyID)
			c.obfsCfg = cfg
			if len(raw) > 1 {
				c.obfsCfg.PayloadType = raw[1] & 0x7F
				if c.obfsCfg.PayloadType == 96 {
					c.obfsCfg.PaddingMax = 60
				}
			}
			writeState.AnnounceDual()
			c.obfsWrite = writeState
			c.notePeerExtension(raw)
			log.Printf("[WRAP] Обновлен ключ на лету для %s (пароль изменился/обновился)", addr.String())
			return m2, addr, nil
		}
		return 0, addr, fmt.Errorf("obfs unwrap: %w", uErr)
	}
	if !c.replay.accept(c.key, raw) {
		return 0, addr, errors.New("wrap: replay")
	}
	c.notePeerExtension(raw)
	return m, addr, nil
}

func (c *wrapPacketConn) notePeerExtension(raw []byte) {
	if obfsPeerWantsExtension(raw) {
		atomic.StoreInt32(&c.peerExt, 1)
	}
	if obfsPeerAcceptsDual(raw) || c.replay.paired() {
		atomic.StoreInt32(&c.peerDual, 1)
	}
}

func (c *wrapPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	bufPtr := wrapReadBufPool.Get().(*[]byte)
	defer wrapReadBufPool.Put(bufPtr)
	wrapped, wErr := c.wrapPayload(p, *bufPtr)
	if wErr != nil {
		return 0, fmt.Errorf("obfs wrap: %w", wErr)
	}
	if _, err := c.inner.WriteTo(wrapped, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *wrapPacketConn) wrapPayload(p, dst []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, net.ErrClosed
	}
	if atomic.LoadInt32(&c.selected) == 0 || len(c.key) != KeyLen {
		return nil, errors.New("wrap: key not selected")
	}
	if c.obfsCfg == nil || c.obfsWrite == nil {
		cfg, cfgErr := NewObfsConfig("audio")
		if cfgErr != nil {
			return nil, fmt.Errorf("wrap: random config: %w", cfgErr)
		}
		writeState, stateErr := NewObfsState()
		if stateErr != nil {
			return nil, fmt.Errorf("wrap: random state: %w", stateErr)
		}
		c.obfsCfg = cfg
		writeState.AnnounceDual()
		c.obfsWrite = writeState
	}
	if atomic.LoadInt32(&c.peerExt) == 1 {
		c.obfsWrite.EnableExtension()
	}
	if atomic.LoadInt32(&c.peerDual) == 1 {
		c.obfsWrite.EnableDual(c.key, c.obfsCfg.SSRC)
	}
	return WrapPacket(c.key, p, c.obfsCfg, c.obfsWrite, dst)
}

func (c *wrapPacketConn) Close() error {
	err := c.inner.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return err
	}
	c.closed = true
	if c.bindingID != "" {
		c.keys.bindings.Delete(c.bindingID)
	}
	zeroBytes(c.key)
	c.key = nil
	return err
}

func (c *wrapPacketConn) LocalAddr() net.Addr                { return c.inner.LocalAddr() }
func (c *wrapPacketConn) SetDeadline(t time.Time) error      { return c.inner.SetDeadline(t) }
func (c *wrapPacketConn) SetReadDeadline(t time.Time) error  { return c.inner.SetReadDeadline(t) }
func (c *wrapPacketConn) SetWriteDeadline(t time.Time) error { return c.inner.SetWriteDeadline(t) }
