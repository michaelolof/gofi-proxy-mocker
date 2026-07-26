# gofi-proxy-mocker

Declare mock HTTP contracts and scenarios in Go, backed by
[`gofi`](https://github.com/michaelolof/gofi) — the same schema controls request binding,
validation, response delivery, OpenAPI 3.0.3 generation, and browsable documentation. Requests
that don't match a declared mock can fall through to a local 404, custom code, or a single real
upstream.

> **Status:** under active development. The public API described below is the target design; see
> [`plans/design.md`](plans/design.md) and [`plans/implementation.md`](plans/implementation.md)
> for the full plan and current progress.

## Installation

```sh
go get github.com/michaelolof/gofi-proxy-mocker
```

## Quick start

```go
server, err := mock.New(mock.Config{
	Address:  ":4000",
	Fallback: mock.NotFound(map[string]any{"error": "no mock matched"}),
	Docs:     mock.Docs{Enabled: true, Title: "Store mock API", Version: "1.0.0"},
}, UsersRoutes())
if err != nil {
	log.Fatal(err)
}
log.Fatal(server.Listen())
```

## Development

This module targets Go 1.24+ and depends on a local checkout of `gofi` during development via the
committed `go.work` file (see [`../gofi/gofi`](../gofi/gofi)); no `replace` directive is ever
committed to `go.mod`.

```sh
go build ./...          # build everything
go vet ./...             # static analysis
gofmt -l .                # list files that need formatting (should be empty)
go test ./...             # unit + integration tests
go test -race ./...       # race detector
```

A `Makefile` wraps these as `make build`, `make vet`, `make fmt`, `make test`, and `make race`; `make
ci` runs the full set CI runs.

## License

[MIT](LICENSE)
