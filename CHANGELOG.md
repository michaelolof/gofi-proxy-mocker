# Changelog

## Unreleased (target: v1.0.0)

### Added

- declarative route groups, methods, cases, fallback handling, and focus filtering
- gofi-backed request binding, response validation, OpenAPI generation, and docs serving
- safe local 404 fallback and single-upstream proxy fallback
- opt-in faker support with tagged, zero-value, list, slice, provider, and custom-engine flows
- opt-in response field overrides through allow-listed request headers
- delivery middleware with mutation, raw send, close, and hang ownership
- built-in fault behaviors for delay, timeout, reset, flaky, and retry
- runtime hooks, inspection support, compatibility fixtures, race coverage, and acceptance examples
- `Server.Test` for in-memory request injection through the full standalone pipeline (no socket),
  mirroring gofi's `Router.Test` signature
