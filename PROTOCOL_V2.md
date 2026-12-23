# NOX wire protocol v2 notes

This document describes the additions in this development revision. It is not a formal security specification.

## Existing TCP stream

The first byte is the UTF-8 destination address length (1..255), followed by `host:port`, then a one-byte status from the server. The remaining stream bytes are the TCP payload in both directions.

## UDP datagram stream

A UDP request uses one NOX session stream per datagram:

```text
0x00 | 0x02 | address_length:u8 | host:port | payload_length:u16be | payload
```

- `0x00` is reserved as a frame marker. It cannot be a valid TCP address length.
- `0x02` identifies the UDP exchange command.
- `address_length` is the byte length of `host:port`.
- `payload_length` is the UDP payload length.

The server responds with:

```text
status:u8 | response_length:u16be | response_payload
```

`status=0` means the remote UDP socket received a response. Nonzero status means the exchange failed. A stream is closed after the one datagram response or timeout.

## SOCKS5

The local inbound now accepts:

- `CONNECT` (command `0x01`) for TCP streams.
- `UDP ASSOCIATE` (command `0x03`) for UDP datagrams.

Fragmented SOCKS UDP datagrams are rejected. Only the no-auth method is supported. UDP requests are accepted from loopback clients only.

## Security and limitations

- This is custom application framing over QUIC/TLS or WSS, not a custom transport protocol.
- QUIC uses TLS 1.3. The NOX PSK authentication is custom and has not been independently audited.
- WSS still relies on possession of a PSK-derived secret URL path; it does not yet have the same explicit per-session exporter HMAC handshake as QUIC.
- The existing UDP obfuscation wrapper is not encryption or authenticated encryption. Do not rely on it for confidentiality or integrity.
- UDP uses one stream per datagram in this revision. It is correct as a first interoperable implementation, but has more overhead than a persistent multiplexed UDP association.
- The server's outbound UDP policy inherits `safeDialer` restrictions and blocks private, loopback and link-local destinations.
