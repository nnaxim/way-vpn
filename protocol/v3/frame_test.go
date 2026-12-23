package v3

import (
	"bytes"
	"errors"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	in := Frame{Type: FrameOpen, Flags: 2, StreamID: 42, Payload: []byte("example.org:443")}
	var b bytes.Buffer
	if err := WriteFrame(&b, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadFrame(&b)
	if err != nil {
		t.Fatal(err)
	}
	if out.Type != in.Type || out.Flags != in.Flags || out.StreamID != in.StreamID || !bytes.Equal(out.Payload, in.Payload) {
		t.Fatalf("round trip mismatch: %#v", out)
	}
}

func TestRejectsOversizedFrame(t *testing.T) {
	var b bytes.Buffer
	err := WriteFrame(&b, Frame{Type: FrameData, Payload: make([]byte, MaxPayload+1)})
	if !errors.Is(err, ErrLength) {
		t.Fatalf("expected ErrLength, got %v", err)
	}
}

func TestRejectsWrongVersion(t *testing.T) {
	b := bytes.NewBuffer(make([]byte, HeaderSize))
	_, err := ReadFrame(b)
	if !errors.Is(err, ErrVersion) {
		t.Fatalf("expected ErrVersion, got %v", err)
	}
}
