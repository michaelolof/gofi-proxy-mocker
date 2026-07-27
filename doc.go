// Package mock lets a Go program declare HTTP exceptions locally and proxy
// everything else to one upstream, without wiring handlers or routers by hand.
//
// A mock contract is built from:
//
//   - Group(...): nest routes under a shared prefix
//   - Route(...): declare one path pattern
//   - GET/POST/...: declare one typed operation schema
//   - Case(...): add ordered predicates and a reply
//   - Default(): add the final unconditional case
//
// Resolution is deterministic and first-match-wins:
//
//  1. gofi binds and validates the operation schema for the matched method/path
//  2. cases run in declaration order
//  3. the first fully matching case resolves a ResponseValue
//  4. optional faker and response-field patches apply to the cloned response
//  5. delivery middleware runs outer-to-inner, then the response is written
//  6. if no case matches, the configured Fallback handles the request
//
// The same gofi schema drives request binding, response validation, OpenAPI
// generation, and docs serving. Dynamic reply functions are never executed to
// infer OpenAPI shapes.
//
// Most users should use New and Listen for a standalone mock server:
//
//	server, err := mock.New(mock.Config{
//		Address: ":4000",
//		Docs:    mock.Docs{Enabled: true, Title: "Users mock", Version: "1.0.0"},
//	}, routes())
//
// Mounted mode is available for advanced embedding into an existing gofi
// router via Server.Mount. By default, mounted mode does not take over the
// host router's unrelated 404/405 handling; opt into WithGlobalFallback only
// when you want the mock fallback to own those misses too.
//
// Proxy is intentionally narrow: one upstream, faithful request/response
// forwarding, and stable 502s on upstream failure. This package is not trying
// to be a general-purpose programmable reverse proxy.
//
// Request-controlled simulation features such as response fields and built-in
// fault behaviors are designed for trusted local/test traffic. Config.Production
// rejects those unsafe controls.
package mock
