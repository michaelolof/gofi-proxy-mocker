# Response fields guide

Response fields let trusted callers override declared JSON body fields per request through a header.

## Enable it

```go
server, err := mock.New(mock.Config{
	ResponseFields: mock.ResponseFields{Enabled: true},
}, routes())
```

By default the header name is `X-Mock-Fields`.

## Allow-list fields

Declare which response body fields may be changed:

```go
m.ResponseFields("code", "trace_id")
```

or narrow further at the case level:

```go
m.Default().ResponseFields("profile.plan").Reply(http.StatusOK, base)
```

## Request format

The header value is JSON:

```text
X-Mock-Fields: {"code":"insufficient_funds","trace_id":"trace_local"}
```

Supported value shapes include:

- strings
- numbers
- booleans
- objects
- arrays
- `null`

## Safety rules

- only declared body paths may change
- status, headers, and delay do not change through this header
- patches still pass through gofi response validation
- invalid input returns 400
- `Config.Production` rejects enabled response fields

Because the patch is applied to a cloned response value, one request's overrides never leak into the
next request.
