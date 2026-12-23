// Package v3 defines the versioned NOX application framing layer.
// It intentionally relies on QUIC/TLS for confidentiality, integrity and peer transport security.
package v3

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Version    = 3
	HeaderSize = 12
	MaxPayload = 1 << 20 // 1 MiB; control frames should be much smaller.
)

type FrameType uint8

const (
	FrameHello FrameType = iota + 1
	FrameHelloAck
	FrameOpen
	FrameOpenResult
	FrameData
	FrameClose
	FramePing
	FramePong
	FrameGoAway
	FrameUDPFlow
)

var (
	ErrVersion  = errors.New("nox v3: unsupported frame version")
	ErrType     = errors.New("nox v3: unknown frame type")
	ErrLength   = errors.New("nox v3: invalid payload length")
	ErrSequence = errors.New("way: unexpected UDP record number")
)

type Frame struct {
	Type     FrameType
	Flags    uint16
	StreamID uint32
	Payload  []byte
}

// Wire format: version(1), type(1), flags(2), stream_id(4), payload_len(4), payload.
func WriteFrame(w io.Writer, f Frame) error {
	if !validType(f.Type) {
		return ErrType
	}
	if len(f.Payload) > MaxPayload {
		return ErrLength
	}
	var h [HeaderSize]byte
	h[0] = Version
	h[1] = byte(f.Type)
	binary.BigEndian.PutUint16(h[2:4], f.Flags)
	binary.BigEndian.PutUint32(h[4:8], f.StreamID)
	binary.BigEndian.PutUint32(h[8:12], uint32(len(f.Payload)))
	if err := writeBlock(w, h[:]); err != nil {
		return fmt.Errorf("write frame header: %w", err)
	}
	if len(f.Payload) > 0 {
		if err := writeBlock(w, f.Payload); err != nil {
			return fmt.Errorf("write frame payload: %w", err)
		}
	}
	return nil
}

func ReadFrame(r io.Reader) (Frame, error) {
	var h [HeaderSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Frame{}, err
	}
	if h[0] != Version {
		return Frame{}, ErrVersion
	}
	t := FrameType(h[1])
	if !validType(t) {
		return Frame{}, ErrType
	}
	n := binary.BigEndian.Uint32(h[8:12])
	if n > MaxPayload {
		return Frame{}, ErrLength
	}
	f := Frame{Type: t, Flags: binary.BigEndian.Uint16(h[2:4]), StreamID: binary.BigEndian.Uint32(h[4:8]), Payload: make([]byte, int(n))}
	if _, err := io.ReadFull(r, f.Payload); err != nil {
		return Frame{}, err
	}
	return f, nil
}

func validType(t FrameType) bool { return t >= FrameHello && t <= FrameUDPFlow }

func writeBlock(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
