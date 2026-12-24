package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

// UDPExchange carries one UDP datagram through a Way v2 session stream.
// A dedicated stream per datagram keeps the first UDP implementation simple
// and transport-independent (QUIC and WSS share the same framing).
func (e *Engine) UDPExchange(host string, port int, payload []byte) ([]byte, error) {
	if host == "" || port < 1 || port > 65535 || len(payload) > 65507 {
		return nil, errors.New("invalid UDP destination or payload")
	}
	if e.router.Direct(host) {
		c, err := net.DialTimeout("udp", net.JoinHostPort(host, strconv.Itoa(port)), 5*time.Second)
		if err != nil {
			return nil, err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err = c.Write(payload); err != nil {
			return nil, err
		}
		buf := make([]byte, 65507)
		n, err := c.Read(buf)
		if err != nil {
			return nil, err
		}
		e.Stats.Up.Add(int64(len(payload)))
		e.Stats.Down.Add(int64(n))
		return buf[:n], nil
	}

	s, err := e.session()
	if err != nil {
		return nil, err
	}
	st, err := s.Open()
	if err != nil {
		return nil, err
	}
	defer st.Close()

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if len(addr) > 255 {
		return nil, errors.New("UDP destination is too long")
	}
	if len(payload) > 65535 {
		return nil, errors.New("UDP payload is too large")
	}
	frame := make([]byte, 0, 5+len(addr)+len(payload))
	frame = append(frame, 0, 2, byte(len(addr))) // reserved frame marker + UDP command
	frame = append(frame, addr...)
	var size [2]byte
	binary.BigEndian.PutUint16(size[:], uint16(len(payload)))
	frame = append(frame, size[:]...)
	frame = append(frame, payload...)
	if _, err = st.Write(frame); err != nil {
		return nil, err
	}
	status, err := readN(st, 1)
	if err != nil {
		return nil, err
	}
	if status[0] != 0 {
		return nil, fmt.Errorf("remote UDP dial failed")
	}
	length, err := readN(st, 2)
	if err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(length))
	response, err := readN(st, n)
	if err == nil {
		e.Stats.Up.Add(int64(len(payload)))
		e.Stats.Down.Add(int64(len(response)))
	}
	return response, err
}
