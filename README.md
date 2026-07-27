# gofi-proxy-mocker

`gofi-proxy-mocker` lets you declare the HTTP requests you want to intercept locally, return
typed mock responses for those cases, and proxy everything else to one real upstream. The same
gofi schema powers request binding, response validation, OpenAPI generation, and the optional docs
UI, so the mock contract stays declarative instead of drifting across handlers, fixtures, and docs.

## Install

```sh
go get github.com/michaelolof/gofi-proxy-mocker@latest
```

Requires Go 1.24+.

## Five-minute quick start: pure mock

```go
package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type getUserSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id" validate:"required"`
		}
	}
	Ok struct {
		Body struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
	}
}

func routes() mock.Routes {
	return mock.Group("/users",
		mock.Route("/:id",
			mock.GET(getUserSchema{}, func(m *mock.Method[getUserSchema]) {
				m.Info(mock.Operation{
					ID:      "getUser",
					Summary: "Return a mocked user",
					Tags:    []string{"users"},
				})
				m.Default().Reply(http.StatusOK, struct {
					Body struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					}
				}{
					Body: struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					}{ID: "user_123", Name: "Grace"},
				})
			}),
		),
	)
}

func main() {
	server, err := mock.New(mock.Config{
		Address: ":4000",
		Docs:    mock.Docs{Enabled: true, Title: "Users mock", Version: "1.0.0"},
	}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
```

Now:

- `GET /users/123` returns the mocked response
- `GET /docs` serves the docs UI
- `GET /docs/q/openapi` serves the generated OpenAPI document by default

## Five-minute quick start: partial mock + proxy

```go
package main

import (
	"log"
	"net/http"
	"os"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type createPaymentSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id" validate:"required"`
		}
		Header struct {
			Scenario string `json:"x-scenario"`
		}
	}
	PaymentRequired struct {
		Body struct {
			Code string `json:"code"`
		}
	}
}

func routes() mock.Routes {
	return mock.Group("/payments",
		mock.Route("/:id",
			mock.POST(createPaymentSchema{}, func(m *mock.Method[createPaymentSchema]) {
				m.Info(mock.Operation{ID: "createPayment", Tags: []string{"payments"}})
				m.Case("declined-card").
					When(func(s *createPaymentSchema) bool {
						return s.Request.Header.Scenario == "declined"
					}).
					Reply(http.StatusPaymentRequired, struct {
						Body struct {
							Code string `json:"code"`
						}
					}{
						Body: struct {
							Code string `json:"code"`
						}{Code: "card_declined"},
					})
				// No default: ordinary requests fall through to the upstream.
			}),
		),
	)
}

func main() {
	upstreamURL := os.Getenv("UPSTREAM_URL")
	server, err := mock.New(mock.Config{
		Address:  ":4000",
		Fallback: mock.Proxy(upstreamURL),
		Docs:     mock.Docs{Enabled: true, Title: "Payments mock", Version: "1.0.0"},
	}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
```

Now:

- `POST /payments/123` with `X-Scenario: declined` returns a local mock
- `POST /payments/123` without that header proxies upstream
- unknown paths and method misses proxy too, because the fallback owns misses

## Core ideas

- `Group(...)` nests routes under a shared prefix.
- `Route(...)` declares one path pattern.
- `GET/POST/...` declare one HTTP operation and its typed schema.
- `Case(...)` adds ordered match branches.
- `Default()` adds the final unconditional branch for that operation.
- If no case matches, the request reaches the configured `Fallback`.

Cases are first-match wins. Later cases never run once one case fully matches.

## Request matching model

Use the typed schema when the request shape is normal:

- path params
- query values
- headers
- cookies
- JSON, form, multipart, and custom gofi-backed request bodies

Use `WhenRequest(...)` when you need the raw immutable request snapshot instead:

- repeated headers/query values
- raw request bytes
- unusual content types or byte-level matching

## Delivery and simulation features

These are all opt-in:

- faker-driven dynamic values
- response field overrides from request headers
- middleware that can mutate or fully take over delivery
- built-in fault behaviors: delay, timeout, reset, flaky, retry

They are designed for trusted local or test traffic, not arbitrary public clients. `Config.Production`
rejects request-controlled features like response fields, behaviors, and focus filtering.

## Testing

`server.Test(...)` injects a request through the full standalone pipeline and records the response,
with no socket and no `Start`/`Listen`. It runs exactly what a live request would — schema
binding/validation, ordered case matching, fallback on miss (including method misses), faker,
response-field patching, delivery middleware, and behaviors — and reuses gofi's `TestOptions` /
`InjectResponse` shapes:

```go
server, err := mock.New(mock.Config{ /* ... */ }, routes())
if err != nil {
	t.Fatal(err)
}

resp, err := server.Test(gofi.TestOptions{
	Method:  http.MethodGet,
	Path:    "/users/42",
	Headers: map[string]string{"X-Scenario": "declined"},
	// Query, Paths, Cookies, and Body (io.Reader) are also available.
})
if err != nil {
	t.Fatal(err)
}
// resp.StatusCode int, resp.HeaderMap http.Header, resp.Body []byte
```

`Test` works before the server is started and after it is closed. Use `server.Start()` with a real
`http.Client` when you specifically need the socket/transport path (for example, connection reset or
hang behaviors, which require a real connection).

## Standalone vs mounted

Most users should start with `mock.New(...)` and `server.Listen()`.

Use `server.Mount(router)` only when you already own a larger gofi router and want to embed the
mock routes inside it. Mounted mode keeps the host router in charge of unrelated 404/405 handling
unless you explicitly opt into `mock.WithGlobalFallback()`.

## OpenAPI and docs

OpenAPI comes from registered gofi schemas, not from executing reply functions. In the current gofi
integration, documented paths keep router-style patterns like `:id` and `*path`. The docs UI path
and the OpenAPI JSON path can be configured independently through `Docs.Path` and `Docs.SpecPath`.

## Examples

- [examples/standalone/main.go](./examples/standalone/main.go)
- [examples/partial_proxy/main.go](./examples/partial_proxy/main.go)
- [examples/users/main.go](./examples/users/main.go)
- [examples/faker/main.go](./examples/faker/main.go)
- [examples/response_fields/main.go](./examples/response_fields/main.go)
- [examples/middleware_corrupt_json/main.go](./examples/middleware_corrupt_json/main.go)
- [examples/mount_advanced/main.go](./examples/mount_advanced/main.go)
- [examples/acceptanceapp/main.go](./examples/acceptanceapp/main.go)

## Guides

- [Package docs](./doc.go)
- [Faker guide](./docs/faker.md)
- [Response fields guide](./docs/response-fields.md)
- [Middleware guide](./docs/middleware.md)
- [Behaviors guide](./docs/behaviors.md)
- [OpenAPI and docs guide](./docs/openapi.md)
- [Migration guide](./docs/migration.md)
- [Security and operations notes](./docs/security.md)
- [Release notes and checklist](./docs/release.md)

## Development

```sh
go build ./...
go vet ./...
gofmt -l .
go test ./...
go test -race ./...
bash scripts/check-no-local-replace.sh
```

## License

[MIT](LICENSE)
