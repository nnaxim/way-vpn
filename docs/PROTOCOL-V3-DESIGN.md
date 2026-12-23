# NOX Protocol v3 — design draft

Status: **design + isolated framing prototype; not wired into the live client/server yet**.

## Product goal

NOX v3 is a cross-platform, user-operated VPN client/server with one profile format, one session model and pluggable standard transports. The product must report only capabilities that are actually active.

## Layering

1. **Network adapter** — Linux TUN and Windows Wintun. Owns routes, DNS, MTU and rollback.
2. **Packet engine** — IP packet processing, TCP/UDP forwarding, DNS policy and flow lifecycle. Must not silently downgrade to a TCP-only proxy while displaying “VPN”.
3. **NOX session protocol** — version negotiation, authenticated session, stream/datagram open, close, keepalive, flow control and graceful shutdown.
4. **Transport** — QUIC/TLS 1.3 as the preferred transport; WebSocket over TLS as an explicitly selected compatibility transport. No custom cryptography.
5. **Desktop** — Fyne native UI; privileged network helper is a separate process/service, not the whole GUI running as Administrator/root.

## v3 frame prototype

`protocol/v3` defines a bounded binary frame envelope:

- version: 1 byte
- type: 1 byte
- flags: 2 bytes
- stream ID: 4 bytes
- payload length: 4 bytes
- payload: 0..1 MiB

Frame types: HELLO, HELLO_ACK, OPEN, OPEN_RESULT, DATA, CLOSE, PING, PONG, GOAWAY.

This is only the framing primitive. Before production use, the protocol still needs a reviewed handshake transcript, key lifecycle, replay semantics, stream state machine, datagram fragmentation rules, congestion/flow-control policy, capability negotiation and interoperability tests. QUIC/TLS provides transport confidentiality and integrity; NOX must not invent ciphers or claim that a custom frame format is cryptographically secure.

## Security rules

- Remove the old XOR/BLAKE2 obfuscation layer from any production path. It is not authenticated encryption and must not be described as security.
- Keep certificate verification enabled. Pinning must have a documented rotation/recovery process.
- Never put a long-lived PSK in logs. `nox://` links contain credentials and must be treated as secrets.
- Validate all lengths, addresses, flags and state transitions before allocation or dialing.
- The server must enforce per-client connection, stream and bandwidth limits.
- TUN must restore routes and DNS on normal shutdown and recover safely after crashes.
- DNS and IPv6 behavior must be explicit; no “connected” status until the packet path is verified.

## Transport visibility / privacy modes

The product may expose honest, user-selectable standard transports (QUIC/TLS and WebSocket/TLS) for network compatibility. NOX v3 does **not** implement deceptive protocol impersonation, DPI evasion, traffic camouflage, domain fronting, covert channels or stealth modes. UI must name the actual transport and never claim that traffic is invisible or undetectable.

## Routing modes

- **Smart**: apply explicit domain/CIDR rules; show the rule source and decision.
- **Global**: route supported IPv4 and IPv6 traffic through the tunnel, with a protected endpoint bypass route.
- **Direct**: no tunnel routing.

## Release gates

A release cannot be called a full VPN until Linux and Windows pass:

- IPv4 TCP and UDP end-to-end tests
- IPv6 leak test or explicit IPv6 block policy
- DNS leak test
- route/DNS rollback after disconnect
- abrupt process termination recovery
- sleep/resume and network-change tests
- MTU/fragmentation and long-running throughput tests
- independent protocol/security review
