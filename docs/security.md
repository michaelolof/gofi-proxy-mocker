# Security and operations notes

## Trusted-environment assumptions

Request-controlled simulation features are meant for trusted local/test callers:

- response field overrides
- behavior-control headers
- terminal middleware that can close or hang connections

Do not expose those features to arbitrary public traffic.

## Production mode

`Config.Production` rejects:

- `Config.ResponseFields.Enabled`
- non-empty `Config.Behaviors`
- non-empty `Config.Focus`

## Proxy notes

The built-in proxy:

- forwards to one fixed upstream
- strips hop-by-hop headers
- returns stable `502 bad gateway` errors on upstream failure
- preserves raw path/query fidelity

It is not a streaming programmable reverse proxy.

## Logging defaults

The built-in hooks avoid logging request bodies, authorization headers, cookies, or response-field
override payloads by default. If you add your own logging hooks or middleware, keeping sensitive
data out of logs is your responsibility.

## Concurrency

Dynamic reply functions, custom faker engines, and middleware may run concurrently across requests.
Shared mutable state inside user callbacks must be synchronized by the caller.
