# Middleware guide

Delivery middleware runs after a case resolves and before the final response is written.

## Where middleware can be installed

- globally through `Config.Middleware`
- around groups through `mock.WithMiddleware(...)`
- per operation through `Method.Use(...)`

Ordering is deterministic: global outermost, then outer groups to inner groups, then operation
middleware.

## What middleware receives

`DeliveryContext` includes:

- `Request`: immutable raw request snapshot
- `Operation`: matched method/pattern/operation identity
- `Case`: matched case identity
- `Response`: mutable resolved response
- `Fields`: decoded response-field patch payload, if present

## Ordinary mutation

```go
func stampHeader(ctx *mock.DeliveryContext, next mock.DeliveryNext) error {
	ctx.Response.Headers.Set("X-Mock", "1")
	return next(ctx)
}
```

## Terminal ownership

Middleware can take over delivery completely:

- `ctx.SendRaw(...)`
- `ctx.CloseConnection()`
- `ctx.Hang()`

Once terminal ownership is taken, later middleware and ordinary delivery may not write a second
response.

## Waiting

`ctx.Wait(duration)` blocks with cancellation awareness. Use it for dynamic delays that depend on
request context or response content.

## Concurrency responsibility

Middleware instances are reused across requests. Keep shared state synchronized, or prefer
stateless middleware.
