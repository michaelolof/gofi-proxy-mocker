Intentional observable differences from the TypeScript proxy-mocker:

- Go contracts use typed gofi schemas instead of TypeScript conditional-type inference.
- Standalone mode defaults to a safe local 404 fallback, not implicit passthrough.
- OpenAPI output keeps gofi's canonical `:id` and `*path` route syntax.
- Contracts are frozen at startup; there is no hot mutation of route graphs after `New`/`Mount`.
- Mounted mode preserves host-router ownership by default unless global fallback is opted in.
