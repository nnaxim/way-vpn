package v3

import (
	"encoding/binary"
	"io"
)

// Each direction has its own sequence starting at zero. The enclosing
// reliable stream provides ordering. A malformed record ends the flow.
const MaxDatagram = 65507

func WriteDatagram(w io.Writer, seq uint32, data []byte) error {
	if len(data) > MaxDatagram {
		return ErrLength
	}
	b := make([]byte, 6+len(data))
	binary.BigEndian.PutUint32(b, seq)
	binary.BigEndian.PutUint16(b[4:], uint16(len(data)))
	copy(b[6:], data)
	return writeBlock(w, b)
}

func ReadDatagram(r io.Reader, seq uint32, buf []byte) ([]byte, error) {
	var h [6]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	if binary.BigEndian.Uint32(h[:]) != seq {
		return nil, ErrSequence
	}
	n := int(binary.BigEndian.Uint16(h[4:]))
	if n > MaxDatagram || n > len(buf) {
		return nil, ErrLength
	}
	_, err := io.ReadFull(r, buf[:n])
	return buf[:n], err
}
