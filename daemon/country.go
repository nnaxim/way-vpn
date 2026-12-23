package daemon

import (
	"encoding/binary"
	"io"
	"net/netip"
	"os"
	"strings"
	"sync"
)

var countries sync.Map

// Read only the local GeoIPList protobuf. Never send profile addresses
// to an online lookup service or resolve profile hostnames in the background.
func country(host string) string {
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ""
	}
	if cached, ok := countries.Load(ip); ok {
		return cached.(string)
	}
	for _, path := range []string{"/usr/local/share/xray/geoip.dat", "/usr/local/share/v2ray/geoip.dat", "/usr/share/v2ray/geoip.dat"} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, 64<<20))
		f.Close()
		if err != nil {
			continue
		}
		if code := lookupCountry(b, ip.Unmap()); code != "" {
			countries.Store(ip, code)
			return code
		}
	}
	countries.Store(ip, "")
	return ""
}

func field(b []byte, tag byte) ([]byte, []byte) {
	if len(b) < 2 || b[0] != tag {
		return nil, nil
	}
	size, n := binary.Uvarint(b[1:])
	if n <= 0 || size > uint64(len(b)-1-n) {
		return nil, nil
	}
	return b[n+1 : n+1+int(size)], b[n+1+int(size):]
}

func lookupCountry(b []byte, ip netip.Addr) string {
	for len(b) > 0 {
		entry, rest := field(b, 10)
		b = rest
		code, ranges := field(entry, 10)
		if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
			continue
		}
		for len(ranges) > 0 {
			cidr, next := field(ranges, 18)
			ranges = next
			raw, prefix := field(cidr, 10)
			if len(prefix) < 2 || prefix[0] != 16 || len(raw)*8 != ip.BitLen() {
				continue
			}
			bits, n := binary.Uvarint(prefix[1:])
			base, ok := netip.AddrFromSlice(raw)
			if ok && n > 0 && bits > 0 && bits <= 128 && netip.PrefixFrom(base, int(bits)).Contains(ip) {
				return string(code)
			}
		}
	}
	return ""
}
