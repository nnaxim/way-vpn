package core

import (
	"errors"
	"net"
	"testing"
	"time"
)

type testV3Stream struct{ net.Conn }

func (s testV3Stream) CloseWrite() error { return s.Conn.Close() }

type testV3Session struct{ Stream }

func (s testV3Session) Open() (Stream, error)   { return s.Stream, nil }
func (s testV3Session) Accept() (Stream, error) { return s.Stream, nil }
func (s testV3Session) Done() <-chan struct{}   { return nil }

func TestV3OpenRoundTrip(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	client.SetDeadline(time.Now().Add(time.Second))
	server.SetDeadline(time.Now().Add(time.Second))
	go handleStream(testV3Stream{server})

	// An invalid endpoint forces a framed error without dialing the network.
	_, err := openV3(testV3Session{testV3Stream{client}}, "no-port")
	if !errors.Is(err, errRemoteDial) {
		t.Fatalf("expected a v3 remote open failure, got %v", err)
	}
}

func TestV31NegotiationRoundTrip(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	client.SetDeadline(time.Now().Add(time.Second))
	server.SetDeadline(time.Now().Add(time.Second))
	go handleStream(testV3Stream{server})

	rtt, err := negotiate(testV3Session{testV3Stream{client}}, 31)
	if err != nil || rtt < 1 {
		t.Fatalf("expected negotiated capabilities and RTT, got %d ms, %v", rtt, err)
	}
}
