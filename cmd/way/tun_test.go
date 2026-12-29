package main

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestMissingTunEndpoint(t *testing.T) {
	if err := serveTun(nil, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("expected endpoint error")
	}
}

func TestTunUsesBoundProxyAndPreservesEndpoints(t *testing.T) {
	args := []string{"--proxy", "127.0.0.1:51807", "192.0.2.1", "192.0.2.2"}
	proxy, endpoints, err := parseTunArgs(args)
	if err != nil || proxy != args[1] || !slices.Equal(endpoints, args[2:]) {
		t.Fatalf("got proxy %q, endpoints %v, error %v", proxy, endpoints, err)
	}
}

func TestTunRejectsInvalidProxy(t *testing.T) {
	for _, address := range []string{"", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1", "0.0.0.0:1234", "192.0.2.9:1234", "localhost:1234"} {
		if _, _, err := parseTunArgs([]string{"--proxy", address, "192.0.2.1"}); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
}
