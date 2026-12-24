package core

import (
	"context"
	"crypto/tls"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"way/protocol/v3"
)

func TestWay32LocalQUIC(t *testing.T) {
	cert, pin, err := LoadOrCreateCert(filepath.Join(t.TempDir(), "server.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	const key = "local-test-only"
	tr := &quic.Transport{Conn: newObfs(pc, key)}
	defer tr.Close()
	ln, err := tr.Listen(&tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13}, quicConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		if c, err := ln.Accept(ctx); err == nil {
			serveQUIC(c, key)
		}
	}()
	port := strconv.Itoa(pc.LocalAddr().(*net.UDPAddr).Port)
	e := NewEngine(&Profile{Version: v3.Profile32, Server: "127.0.0.1", PSK: key, Transports: []Transport{{Type: "quic", Ports: port, Pin: pin}}})
	if err := e.VerifyV3(); err != nil {
		t.Fatal(err)
	}
}
