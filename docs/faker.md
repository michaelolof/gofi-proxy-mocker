# Faker guide

`gofi-proxy-mocker` can fill response values dynamically through `github.com/go-faker/faker/v4`.

## When faker runs

Faker is opt-in. It runs only when one of these is configured:

- `Config.Faker`
- `Method.Fake(...)`
- `CaseBuilder.Fake(...)`
- an explicit `mock.Faked(...)`, `mock.FakedWith(...)`, `mock.FakeList(...)`, or `mock.FakeSlice(...)`

Precedence is:

1. explicit `Faked...` wrapper policy
2. case policy
3. operation policy
4. server default policy

## Modes

- `mock.TaggedFields(...)` fills only exported fields carrying a non-skip `faker` tag
- `mock.ZeroValues(...)` fills exported zero-valued fields, tagged or untagged

Use `mock.Only(...)` and `mock.Except(...)` to narrow which field paths may be touched.

## Common patterns

```go
m.Default().Reply(http.StatusOK, mock.Faked(userResponse{
	Body: userBody{Role: "admin"},
}, mock.TaggedFields()))
```

```go
m.Default().Reply(http.StatusOK, mock.FakedWith(func(out *userResponse) {
	out.Body.Email = "fixed@example.com"
	out.Body.Active = false // intentional zero/false override
}, mock.ZeroValues()))
```

```go
m.Default().Reply(http.StatusOK, mock.FakeList[userBody](3, func(i int, item *userBody) {
	item.Role = "member"
}, mock.TaggedFields()))
```

## Lists and slices

- `mock.FakeList[T]` returns a generated `[]T`
- `mock.FakeSlice[R, T]` fills one slice field inside a larger response wrapper

Both are per-request and generate fresh values each time.

## Providers and engines

- `FakerConfig.Providers` registers custom faker tags at startup
- `FakerConfig.Engine` replaces the default faker engine

Provider registration is process-global because the upstream faker dependency keeps a global
provider registry. This library rejects conflicting registrations instead of silently overwriting
them.

## Determinism

The default upstream faker dependency does not expose a stable per-engine seed contract through this
API, so the default engine intentionally makes no deterministic-seed promise. If you need exact
repeatability, provide a custom `StructFaker`.
