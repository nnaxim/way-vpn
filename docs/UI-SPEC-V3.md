# Way Desktop v3 — UI specification

## Visual direction

Quiet, precise, compact. Dark graphite background, restrained violet accent, green only for verified connected state, amber for connecting/degraded and red for errors. No gradients, neon glow, decorative charts or fake activity.

## Main window

- Header: Way mark, current profile, settings button.
- Primary connection card: large state label, endpoint/location, one clear Connect/Disconnect action.
- Session facts: actual transport, tunnel mode, assigned interface, uptime.
- Traffic: upload/download rates and session totals. If unavailable, show “—”, never fabricated zeros that imply measurement.
- Routing selector: Smart / Global / Direct with one-line descriptions.
- Import: paste `way://` or open profile file; show server, transport and credential warning before save.

## Navigation

1. Connect
2. Servers
3. Routing
4. Diagnostics
5. Settings

Server installation belongs in a guided wizard, not the primary connection screen. SSH host-key fingerprint must be displayed and confirmed before credentials are sent.

## Interaction states

`Disconnected → Preparing → Connecting → Verifying route → Connected → Disconnecting → Disconnected`.

Error states are actionable and specific: missing driver, privilege denied, handshake failed, DNS setup failed, route conflict, endpoint unreachable. A failed TUN start must stop the proxy session or explicitly label the fallback as “Proxy only”.

## Accessibility

Keyboard navigation, visible focus, scalable text, minimum 44px-equivalent targets where platform allows, no state communicated by color alone.
