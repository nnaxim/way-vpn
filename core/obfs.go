package core

import (
	"crypto/rand"
	"crypto/sha256"
	"net"
	"sync"

	"golang.org/x/crypto/blake2b"
)

// Salamander-подобная обфускация UDP:
// packet = salt(8) || (payload XOR blake2b256(key || salt))
// Для DPI каждый пакет — случайный шум, QUIC-заголовок не виден.

const saltLen = 8

type obfsConn struct {
	net.PacketConn
	key  []byte
	pool sync.Pool
}

func newObfs(pc net.PacketConn, psk string) *obfsConn {
	k := sha256.Sum256([]byte("nox-obfs|" + psk))
	return &obfsConn{
		PacketConn: pc,
		key:        k[:],
		pool:       sync.Pool{New: func() any { b := make([]byte, 2048); return &b }},
	}
}

func (o *obfsConn) xor(buf, salt []byte) {
	in := make([]byte, 0, len(o.key)+len(salt))
	in = append(in, o.key...)
	in = append(in, salt...)
	h := blake2b.Sum256(in)
	for i := range buf {
		buf[i] ^= h[i%32]
	}
}

func (o *obfsConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, addr, err := o.PacketConn.ReadFrom(p)
		if err != nil {
			return 0, addr, err
		}
		if n <= saltLen {
			continue
		}
		o.xor(p[saltLen:n], p[:saltLen])
		copy(p, p[saltLen:n])
		return n - saltLen, addr, nil
	}
}

func (o *obfsConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	bp := o.pool.Get().(*[]byte)
	defer o.pool.Put(bp)
	buf := *bp
	if len(p)+saltLen > len(buf) {
		buf = make([]byte, len(p)+saltLen)
	}
	rand.Read(buf[:saltLen])
	copy(buf[saltLen:], p)
	o.xor(buf[saltLen:saltLen+len(p)], buf[:saltLen])
	if _, err := o.PacketConn.WriteTo(buf[:saltLen+len(p)], addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func bigBuf(pc net.PacketConn) {
	if u, ok := pc.(*net.UDPConn); ok {
		u.SetReadBuffer(8 << 20)
		u.SetWriteBuffer(8 << 20)
	}
}
