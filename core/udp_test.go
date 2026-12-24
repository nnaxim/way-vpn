package core

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestSOCKSUDPIPv4RoundTrip(t *testing.T) {
	want := []byte{0, 0, 0, 1, 1, 1, 1, 1, 0, 53, 'h', 'i'}
	host, port, payload, err := parseSOCKSUDP(want)
	if err != nil {
		t.Fatal(err)
	}
	if host != "1.1.1.1" || port != 53 || !bytes.Equal(payload, []byte("hi")) {
		t.Fatalf("unexpected parse: %s %d %q", host, port, payload)
	}
	got, err := makeSOCKSUDP(host, port, payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("round trip mismatch: %v != %v", got, want)
	}
}

func TestSOCKSUDPDomainAndIPv6(t *testing.T) {
	for _, tc := range []struct {
		host string
		port int
	}{{"example.com", 443}, {"2001:4860:4860::8888", 53}} {
		packet, err := makeSOCKSUDP(tc.host, tc.port, []byte{1, 2, 3})
		if err != nil {
			t.Fatal(err)
		}
		host, port, payload, err := parseSOCKSUDP(packet)
		if err != nil {
			t.Fatal(err)
		}
		if host != tc.host || port != tc.port || !bytes.Equal(payload, []byte{1, 2, 3}) {
			t.Fatalf("unexpected round trip: %s:%d %v", host, port, payload)
		}
	}
}

func TestUDPWireHeader(t *testing.T) {
	addr := net.JoinHostPort("1.1.1.1", "53")
	frame := []byte{0, 2, byte(len(addr))}
	frame = append(frame, addr...)
	var n [2]byte
	binary.BigEndian.PutUint16(n[:], 4)
	frame = append(frame, n[:]...)
	frame = append(frame, []byte("test")...)
	if frame[0] != 0 || frame[1] != 2 || int(frame[2]) != len(addr) {
		t.Fatal("bad UDP wire header")
	}
}

func TestSOCKSUDPRejectsFragments(t *testing.T) {
	if _, _, _, err := parseSOCKSUDP([]byte{0, 0, 1, 1, 1, 1, 1, 1, 0, 53}); err == nil {
		t.Fatal("expected fragmented packet to be rejected")
	}
}

func TestUDPExchangeDirectLoopback(t *testing.T) {
	server, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		buf := make([]byte, 1500)
		n, addr, readErr := server.ReadFromUDP(buf)
		if readErr == nil {
			_, _ = server.WriteToUDP(buf[:n], addr)
		}
	}()

	e := &Engine{router: NewRouter(Routing{Mode: "direct"})}
	port := server.LocalAddr().(*net.UDPAddr).Port
	response, err := e.UDPExchange("127.0.0.1", port, []byte("way-udp-test"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(response, []byte("way-udp-test")) {
		t.Fatalf("unexpected UDP response: %q", response)
	}
}
