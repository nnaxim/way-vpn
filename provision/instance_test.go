package provision

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"way/core"
)

func TestChooseUDPPort(t *testing.T) {
	for _, tc := range []struct{ out, want string }{
		{"WAY_PORTS_OK\n", "443"},
		{"UDP=01BB\nWAY_PORTS_OK\n", "31000"},
		{"WAY=443\nUDP=7918\nWAY=31001\nWAY_PORTS_OK\n", "31002"},
		{"UDP=01BB\n", ""},
		{"UDP=bad-input\nWAY_PORTS_OK\n", ""},
	} {
		got, err := selectPort(func(string) (string, error) { return tc.out, nil })
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%q => %q, %v", tc.out, got, err)
		}
	}
	var full strings.Builder
	full.WriteString("WAY=443\n")
	for p := 31000; p <= 31999; p++ {
		fmt.Fprintf(&full, "WAY=%d\n", p)
	}
	full.WriteString("WAY_PORTS_OK\n")
	if _, err := selectPort(func(string) (string, error) { return full.String(), nil }); err == nil {
		t.Fatal("port range exhausted")
	}
	if _, err := selectPort(func(string) (string, error) { return "", errors.New("SSH error") }); err == nil {
		t.Fatal("ignored SSH error")
	}
}

func TestSeparateInstances(t *testing.T) {
	first, _ := serviceFor("home")
	second, err := serviceFor("Office-2")
	if err != nil || second.name != "way-office-2.service" || second.bin == first.bin || second.config == first.config {
		t.Fatal(first, second, err)
	}
	if strings.Contains(second.rollback(), first.name) || strings.Contains(second.rollback(), first.dir) {
		t.Fatal("rollback affects first service")
	}
	for _, invalid := range []string{"", ".", "..", "a.", "bad/name", "bad name", "x;exit", strings.Repeat("x", 49)} {
		if _, err := serviceFor(invalid); err == nil {
			t.Fatalf("invalid instance %q accepted", invalid)
		}
	}
}

func TestProfilesNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "one.json")
	p := core.Profile{Server: "192.0.2.1", Name: "one", Instance: "one", PSK: "first", Transports: []core.Transport{{Type: "quic", Ports: "443", Pin: strings.Repeat("0", 64)}}}
	if err := p.SaveNew(path); err != nil {
		t.Fatal(err)
	}
	if err := checkName(dir, "ONE"); err == nil {
		t.Fatal("accepted duplicate")
	}
	before, _ := os.ReadFile(path)
	p.Name = "two"
	p.Instance = "two"
	p.PSK = "second"
	p.Transports[0].Ports = "31000"
	if err := p.SaveNew(path); err == nil {
		t.Fatal("replaced existing profile")
	}
	if err := p.SaveNew(filepath.Join(dir, "two.json")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("first profile changed")
	}
}
