package core

import (
	"net"
	"way/protocol/v3"
	"testing"
	"time"
)

func TestWay32Hello(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go handleStream(testV3Stream{b})
	if _, err := negotiate(testV3Session{testV3Stream{a}}, v3.Profile32); err != nil {
		t.Fatal(err)
	}
}

func TestWay32Duplex(t *testing.T) {
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	dst, err := net.Dial("udp", peer.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		cmd, err := readN(b, 2)
		if err != nil || string(cmd) != string([]byte{0, v3Command}) {
			t.Error("wrong command")
			return
		}
		frame, err := v3.ReadFrame(b)
		if err != nil || frame.Type != v3.FrameUDPFlow || string(frame.Payload) != "example.org:53" {
			t.Error("invalid flow header")
			return
		}
		serveUDPFlow(testV3Stream{b}, dst)
	}()
	q := make(chan []byte, 2)
	stop := make(chan struct{})
	responses := make(chan string, 3)
	go runFlow(testV3Stream{a}, "example.org:53", q, stop, func(b []byte) error { responses <- string(b); return nil }, func(int) {})
	q <- []byte("first")
	q <- []byte("second")
	var source *net.UDPAddr
	for _, want := range []string{"first", "second"} {
		buf := make([]byte, 64)
		n, addr, err := peer.ReadFromUDP(buf)
		if err != nil || string(buf[:n]) != want {
			t.Fatalf("missing %s: %v", want, err)
		}
		if source != nil && source.String() != addr.String() {
			t.Fatal("UDP source changed")
		}
		source = addr
	}
	for _, want := range []string{"one", "two", "three"} {
		if _, err := peer.WriteToUDP([]byte(want), source); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-responses:
			if got != want {
				t.Fatal(got)
			}
		case <-time.After(time.Second):
			t.Fatal("lost response")
		}
	}
	close(stop)
	select {
	case <-serverDone:
	case <-time.After(time.Second):
		t.Fatal("flow leaked")
	}
}
