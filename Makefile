.PHONY: build vet fmt fmt-check test race cover no-local-replace ci workspace

build:
	go build ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

fmt-check:
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then \
		echo "gofmt needed on:"; echo "$$files"; exit 1; \
	fi

test:
	go test ./...

race:
	go test -race ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

no-local-replace:
	./scripts/check-no-local-replace.sh

ci: fmt-check vet test race no-local-replace

# Recreates the local, gitignored go.work that points go tooling at a sibling
# gofi checkout instead of the pinned published version in go.mod. Requires
# ../gofi/gofi to exist (a sibling checkout of github.com/michaelolof/gofi).
workspace:
	go work init . ../gofi/gofi
