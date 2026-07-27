# OpenAPI and docs guide

OpenAPI generation and docs serving come from gofi.

## Enable docs

```go
server, err := mock.New(mock.Config{
	Docs: mock.Docs{
		Enabled: true,
		Title:   "Payments mock",
		Version: "1.0.0",
		Path:    "/docs",
		SpecPath: "/openapi.json",
	},
}, routes())
```

This serves:

- docs UI at `/docs`
- JSON spec at `/openapi.json`

If `SpecPath` is omitted, it defaults to `Path + "/q/openapi"`.

## Important behavior

- docs are derived from registered schemas
- dynamic reply functions are not executed to infer schemas
- mock response validation still uses gofi's declared response types

## Path conventions

Router patterns use `:id` and `*path`. In the current implementation, the generated OpenAPI paths
keep that canonical gofi route syntax as well.

## Advanced gofi docs options

Use `Docs.Gofi` when you need direct access to gofi's richer docs configuration.
