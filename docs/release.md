# Release notes and checklist

## Target first public release

- module path: `github.com/michaelolof/gofi-proxy-mocker`
- planned initial stable tag: `v1.0.0`
- gofi dependency floor: `github.com/michaelolof/gofi v0.7.18`

## Release checklist

- `go test ./...`
- `go test -race ./...`
- `go vet ./...`
- `gofmt -l .`
- `bash scripts/check-no-local-replace.sh`
- verify examples still build through `go test ./...`
- verify the acceptance application behavior in CI

## Deferred post-v1 work

These are intentionally deferred rather than silently half-shipped in v1:

- broader reverse-proxy customization beyond one upstream
- hot mutation of route graphs after startup
- stronger deterministic faker seeding guarantees
- broader docs/OpenAPI path-shape customization
