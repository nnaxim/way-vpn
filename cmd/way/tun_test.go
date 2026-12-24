package main

import (
	"io"
	"strings"
	"testing"
)

func TestMissingTunEndpoint(t *testing.T) {
	if err := serveTun(nil, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("expected endpoint error")
	}
}
