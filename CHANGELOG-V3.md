# NOX v3 development changelog

- Introduced a separately versioned application-frame codec under `protocol/v3`.
- Added frame type definitions for handshake, stream open/result, data, close, keepalive and graceful shutdown.
- Added strict version/type/length validation and round-trip/rejection tests.
- Updated desktop branding to a v3 development preview, refined dark palette and window proportions, and replaced raw routing enum labels with user-facing labels.
- Added architecture, security and desktop UX specifications.

This is not a wire-compatible v3 client/server release: the new frame codec is isolated and is not yet used by the live transport/session code.
