package v3

import "encoding/binary"

// Profile31 selects minor version negotiation without changing the v3 frame header.
const Profile31 = 31

const (
	Minor31         byte   = 1
	CapabilityOpen  uint16 = 1 << 0
	CapabilityProbe uint16 = 1 << 1
	Capabilities31         = CapabilityOpen | CapabilityProbe
)

// HelloPayload carries the minor version and a two-byte capability mask.
func HelloPayload(capabilities uint16) []byte {
	return []byte{Minor31, byte(capabilities >> 8), byte(capabilities)}
}

func ParseHello(payload []byte) (uint16, bool) {
	if len(payload) != 3 || payload[0] != Minor31 {
		return 0, false
	}
	return binary.BigEndian.Uint16(payload[1:]), true
}

const (
	Profile32                = 32
	Minor32           byte   = 2
	CapabilityUDPFlow uint16 = 1 << 2
	Capabilities32           = Capabilities31 | CapabilityUDPFlow
)

func Hello32() []byte {
	return []byte{Minor32, byte(Capabilities32 >> 8), byte(Capabilities32)}
}
