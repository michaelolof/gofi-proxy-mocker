# Behaviors guide

Built-in behaviors let trusted callers trigger fault scenarios through a request header.

## Enable behaviors

```go
server, err := mock.New(mock.Config{
	BehaviorSessionHeader: "X-Mock-Session",
	Behaviors: map[string]mock.Behaviors{
		"/payments": {
			Retry: &mock.RetryBehavior{Count: 2},
			Delay: &mock.DelayBehavior{Default: 50 * time.Millisecond, Max: 200 * time.Millisecond},
		},
	},
}, routes())
```

By default the control header is `X-Mock-Behavior`.

## Supported behaviors

- `delay`
- `timeout`
- `reset`
- `flaky`
- `retry`

The longest matching configured path prefix wins.

## Notes by behavior

- `DelayBehavior`: replaces the resolved static delay
- `TimeoutBehavior`: hangs or closes the connection after `After`
- `ResetBehavior`: forces a connection reset
- `FlakyBehavior`: fails a percentage of requests, optionally with a synthetic failure payload
- `RetryBehavior`: fails the first `Count` attempts, then allows normal delivery

## Retry state

Retry state is keyed by route prefix and, optionally, a session header such as `X-Mock-Session`.
Call `Server.ResetBehaviorState()` to clear in-memory retry counters.

## Safety

These controls are for local/test use. `Config.Production` rejects configured behaviors.
