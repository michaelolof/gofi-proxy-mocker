# Migration guide

This package is inspired by the TypeScript `proxy-mocker`, but the Go API is intentionally more
typed and gofi-backed.

## Concept mapping

| TypeScript concept | Go equivalent |
| --- | --- |
| `MockRouter` | `mock.Group`, `mock.Route`, `mock.GET/POST/...` |
| `MockProxy` | `mock.Proxy(...)` |
| `createMockServer` | `mock.New(mock.Config{...}, routes...)` |
| `.reply(...)` | `CaseBuilder.Reply(...)`, `ReplyFunc(...)`, `ReplyResponse(...)` |
| `.only()` | `Config.Focus` |

## Similarities

- first-match wins
- route/method/case misses can fall through to a fallback/proxy
- delay/reset/flaky/retry style behaviors are supported

## Intentional differences

- request matching is typed through gofi schemas
- standalone mode defaults to a safe local 404 instead of implicit passthrough
- OpenAPI is owned by gofi, not inferred from runtime reply values
- focus is explicit configuration, not hidden mutable `.only()` state
- mounted mode preserves host-router ownership by default

See [testdata/compatibility/intentional_differences.md](../testdata/compatibility/intentional_differences.md)
for the tracked observable differences.
