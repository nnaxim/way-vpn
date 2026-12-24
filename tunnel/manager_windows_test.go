package tunnel

import (
	"net/netip"
	"testing"
)

func TestEndpointRoutes(t *testing.T) {
	routes := []route{
		{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParseAddr("10.0.0.1"), 1, 90},
		{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParseAddr("192.168.1.1"), 2, 15},
		{netip.MustParsePrefix("192.168.1.0/24"), netip.IPv4Unspecified(), 2, 50},
		{netip.MustParsePrefix("::/0"), netip.MustParseAddr("fe80::1"), 3, 10},
		{netip.MustParsePrefix("203.0.113.99/32"), netip.MustParseAddr("10.0.0.1"), 1, 100},
	}
	got, err := endpointRoutes(routes, []string{"203.0.113.8:443", "203.0.113.8", "[2001:db8::8]:443", "192.168.1.42", "203.0.113.99"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].device != 2 || got[0].prefix.String() != "203.0.113.8/32" || got[0].via.String() != "192.168.1.1" ||
		got[1].device != 3 || got[1].prefix.String() != "2001:db8::8/128" {
		t.Fatalf("incorrect bypass: %+v", got)
	}
	if _, err = endpointRoutes(routes[:2], []string{"2001:db8::2"}); err == nil {
		t.Fatal("unreachable endpoint accepted")
	}
	if _, err = endpointRoutes(routes, []string{" "}); err == nil {
		t.Fatal("empty endpoint accepted")
	}
}

// Read the actual table without creating an adapter or modifying any route.
func TestReadWindowsRoutes(t *testing.T) {
	routes, err := activeRoutes()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read %d active routes", len(routes))
	if len(routes) == 0 {
		t.Fatal("empty routing table")
	}
	for _, r := range routes {
		if !r.prefix.IsValid() || !r.via.IsValid() || r.device == 0 {
			t.Fatalf("invalid route: %+v", r)
		}
		if r.prefix.Bits() == 0 && r.prefix.Addr().Is4() {
			return
		}
	}
	t.Skip("no active IPv4 default gateway")
}

func TestStopBeforeStart(t *testing.T) {
	m := New()
	for range 2 {
		if err := m.Stop(); err != nil {
			t.Fatal(err)
		}
	}
}
