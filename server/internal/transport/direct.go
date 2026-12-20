package transport

import (
	"errors"
	"io"
	"net"
	"time"
)

// directConn — net.Conn поверх уже обфусцированного (RTP-obfs AEAD) UDP-потока
// от wrapPacketListener, без DTLS. Используется для клиентов go_client -notls.
type directConn struct {
	pc   net.PacketConn
	addr net.Addr
}

func (c *directConn) Read(b []byte) (int, error) {
	// wrapPacketConn.ReadFrom возвращает ошибку и на битый/нерасшифрованный
	// пакет (обычное дело при потерях/переупорядочивании на мобильной сети),
	// и на настоящий сбой сокета. Раньше любая из них рвала всю сессию —
	// один битый пакет убивал воркера. Ретраим всё, кроме net.Error (реальная
	// сетевая ошибка/таймаут/закрытие), как уже делает клиентский obfsDirectConn.Read.
	for {
		n, _, err := c.pc.ReadFrom(b)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
				return 0, err
			}
			continue
		}
		return n, nil
	}
}

func (c *directConn) Write(b []byte) (int, error)        { return c.pc.WriteTo(b, c.addr) }
func (c *directConn) Close() error                       { return c.pc.Close() }
func (c *directConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *directConn) RemoteAddr() net.Addr               { return c.addr }
func (c *directConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *directConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *directConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }

// keepalivePong — ответ на keepalive клиента: один байт 0xFF. По нему
// клиент понимает, что поток жив (client/session.go, проверка живости),
// и снимает поток, на котором ответы перестали приходить. Ровно один байт:
// все версии клиента такой пакет молча пропускают (n == 1 && b[0] == 0xFF),
// старые тоже. На однобайтовые keepalive самых старых клиентов не отвечаем —
// им ответ не нужен, и так исключён любой пинг-понг.
var keepalivePong = []byte{0xFF}

func AnswerKeepalive(conn net.Conn, n int) {
	if n < 2 {
		return
	}
	_, _ = conn.Write(keepalivePong)
}

func IsTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}
