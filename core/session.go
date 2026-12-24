package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"io"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/quic-go/quic-go"
)

// Stream / Session — общий интерфейс для всех транспортов.
// Новый транспорт = реализовать эти два интерфейса.

type Stream interface {
	io.ReadWriteCloser
	CloseWrite() error
}

type Session interface {
	Open() (Stream, error)
	Accept() (Stream, error)
	Close() error
	Done() <-chan struct{}
}

// ---- QUIC ----

type quicSession struct{ c quic.Connection }

func (q *quicSession) Open() (Stream, error) {
	s, err := q.c.OpenStreamSync(context.Background())
	if err != nil {
		return nil, err
	}
	return &qStream{s}, nil
}

func (q *quicSession) Accept() (Stream, error) {
	s, err := q.c.AcceptStream(context.Background())
	if err != nil {
		return nil, err
	}
	return &qStream{s}, nil
}

func (q *quicSession) Close() error          { return q.c.CloseWithError(0, "") }
func (q *quicSession) Done() <-chan struct{} { return q.c.Context().Done() }

type qStream struct{ quic.Stream }

func (s *qStream) CloseWrite() error { return s.Stream.Close() }
func (s *qStream) Close() error {
	s.Stream.CancelRead(0)
	return s.Stream.Close()
}

func quicConfig() *quic.Config {
	return &quic.Config{
		InitialPacketSize:              1200,
		MaxIdleTimeout:                 30 * time.Second,
		KeepAlivePeriod:                10 * time.Second,
		InitialStreamReceiveWindow:     8 << 20,
		MaxStreamReceiveWindow:         32 << 20,
		InitialConnectionReceiveWindow: 16 << 20,
		MaxConnectionReceiveWindow:     64 << 20,
		MaxIncomingStreams:             4096,
	}
}

// Привязка аутентификации к конкретной TLS-сессии (replay/MITM не проходят).
func authTag(c quic.Connection, psk string) ([]byte, error) {
	st := c.ConnectionState().TLS
	ek, err := st.ExportKeyingMaterial("way-auth", nil, 32)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, []byte(psk))
	m.Write(ek)
	return m.Sum(nil), nil
}

// ---- yamux (для wss) ----

type ySession struct{ s *yamux.Session }

func (y *ySession) Open() (Stream, error) {
	st, err := y.s.OpenStream()
	if err != nil {
		return nil, err
	}
	return &yStream{st}, nil
}

func (y *ySession) Accept() (Stream, error) {
	st, err := y.s.AcceptStream()
	if err != nil {
		return nil, err
	}
	return &yStream{st}, nil
}

func (y *ySession) Close() error          { return y.s.Close() }
func (y *ySession) Done() <-chan struct{} { return y.s.CloseChan() }

type yStream struct{ *yamux.Stream }

func (s *yStream) CloseWrite() error { return s.Stream.Close() }

func yamuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	c.MaxStreamWindowSize = 16 << 20
	c.KeepAliveInterval = 20 * time.Second
	return c
}

// ---- pipe + статистика ----

type Stats struct {
	Up   atomic.Int64
	Down atomic.Int64
}

type countW struct {
	w io.Writer
	c *atomic.Int64
}

func (x *countW) Write(p []byte) (int, error) {
	n, err := x.w.Write(p)
	x.c.Add(int64(n))
	return n, err
}

// Pipe гоняет байты в обе стороны. local -> remote считается как Up.
func Pipe(local, remote io.ReadWriteCloser, st *Stats) {
	var up, down *atomic.Int64
	if st != nil {
		up, down = &st.Up, &st.Down
	}
	done := make(chan struct{}, 2)
	go func() { copyHalf(remote, local, up); done <- struct{}{} }()
	go func() { copyHalf(local, remote, down); done <- struct{}{} }()
	<-done
	<-done
	local.Close()
	remote.Close()
}

func copyHalf(dst, src io.ReadWriteCloser, c *atomic.Int64) {
	var w io.Writer = dst
	if c != nil {
		w = &countW{dst, c}
	}
	if _, err := io.Copy(w, src); err != nil {
		dst.Close()
		src.Close()
		return
	}
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
	} else {
		dst.Close()
	}
}

func readN(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
