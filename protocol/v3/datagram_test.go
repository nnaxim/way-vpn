package v3

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestDatagramLimits(t *testing.T) {
	var b bytes.Buffer
	buf := make([]byte, MaxDatagram)
	if WriteDatagram(&b, 4, make([]byte, MaxDatagram+1)) != ErrLength {
		t.Fatal("oversize")
	}
	if err := WriteDatagram(&b, 4, buf); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDatagram(bytes.NewReader(b.Bytes()), 5, buf); err != ErrSequence {
		t.Fatal(err)
	}
	if _, err := ReadDatagram(bytes.NewReader(b.Bytes()[:8]), 4, buf); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if data, err := ReadDatagram(&b, 4, buf); err != nil || len(data) != MaxDatagram {
		t.Fatal(err)
	}
}
