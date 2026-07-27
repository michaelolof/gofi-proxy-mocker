# gofi-proxy-mocker — complete agent/model usage guide

> This document is a self-contained, exhaustive reference for using the `gofi-proxy-mocker`
> library correctly. It is written for AI models and engineers who have **no prior context**.
> Read the sections in order the first time. Every public symbol, every behavior, every
> validation rule, and every known gotcha is documented here. If something is not in this
> document, prefer reading the source over guessing.

---

## 0. TL;DR mental model

`gofi-proxy-mocker` lets you **declare the exceptional HTTP responses locally and send everything
else to one real upstream** — without writing a router, handler, or `net/http`/`fasthttp` code by
hand.

- You write **one gofi schema struct per HTTP operation** (method + path). The same schema drives
  request binding, request validation, response validation, OpenAPI generation, and docs.
- Behind each method+path you declare **ordered `Case`s**. The **first fully-matching case wins**.
- If no case matches, a configured **`Fallback`** runs: a safe local 404 (default), custom code, or
  a faithful single-upstream **proxy**.
- Optional, opt-in, **trusted-local-only** simulation layers can post-process a matched response:
  fake data generation, header-driven response-field patching, delivery middleware, and built-in
  fault behaviors (delay/timeout/reset/flaky/retry).

The library is `package mock`. The module path is `github.com/michaelolof/gofi-proxy-mocker`.
It is almost always imported with the explicit alias `mock` (the module's last path element is
`gofi-proxy-mocker`, which is not a valid identifier, so the alias is required in practice):

```go
import mock "github.com/michaelolof/gofi-proxy-mocker"
```

It depends on and is built on top of `github.com/michaelolof/gofi` (the web framework) and
`github.com/valyala/fasthttp` (the transport). You do **not** normally import gofi yourself —
the only exception is advanced `Mount` (see §12).

Requires **Go 1.24+**.

---

## 1. The single most important thing: the gofi schema struct

Everything starts with a schema struct. Get this wrong and nothing works. Read this section
carefully.

A schema struct has two kinds of fields:

1. **`Request`** — an (optional) sub-struct describing the incoming request.
2. **Response fields named after an HTTP status** — each an (optional) sub-struct describing a
   possible response for that status.

### 1.1 The `Request` sub-struct

`Request` may contain any of these sub-structs (all optional; include only what you need):

| Field    | Meaning                          | Populated from                    |
| -------- | -------------------------------- | --------------------------------- |
| `Path`   | Path parameters (`:id`, `*path`) | URL path segments                 |
| `Query`  | Query-string parameters          | `?a=b`                            |
| `Header` | Request headers                  | request headers                   |
| `Cookie` | Request cookies                  | `Cookie:` header                  |
| `Body`   | Request body                     | decoded per content type          |

Field tags:

- `json:"name"` — the wire name for query/header/cookie/body/path fields (header names are matched
  case-insensitively by gofi; use the lower-case header name, e.g. `json:"x-scenario"`).
- `validate:"..."` — gofi validation rules (e.g. `validate:"required"`, `validate:"oneof=a b c"`,
  `validate:"email"`, `validate:"min=18"`). Validation runs before any case predicate.

```go
type getUserSchema struct {
    Request struct {
        Path struct {
            ID string `json:"id" validate:"required"`
        }
        Query struct {
            Expand string `json:"expand" validate:"omitempty,oneof=profile teams"`
        }
        Header struct {
            Scenario string `json:"x-scenario"`
        }
        Cookie struct {
            Session string `json:"session_id"`
        }
    }
    Ok userOK // a response field (see below)
}
```

### 1.2 Response fields (named by HTTP status)

Each response your operation can return is declared as a field **named after the HTTP status**.
The field is a struct that may contain `Body`, `Header`, and/or `Cookie` sub-structs.

```go
type userOK struct {
    Body struct {
        ID   string `json:"id"`
        Name string `json:"name"`
    }
}
```

**The status you later pass to `Reply(status, value)` must map to a response field that exists in
the schema, and the reply value must be that field's type.** This is because the library calls
gofi's `c.Send(status, value)`, which looks up the schema's response rules by status code and
validates `value` against them.

**Status name → HTTP code** (exact per-code field names gofi recognizes — use these):

`Continue`=100, `SwitchingProtocols`=101, `Processing`=102, `EarlyHints`=103,
`Ok`=200, `Created`=201, `Accepted`=202, `NonAuthoritativeInformation`=203, `NoContent`=204,
`ResetContent`=205, `PartialContent`=206, `MultiStatus`=207, `AlreadyReported`=208, `IMUsed`=226,
`MultipleChoices`=300, `MovedPermanently`=301, `Found`=302, `SeeOther`=303, `NotModified`=304,
`TemporaryRedirect`=307, `PermanentRedirect`=308,
`BadRequest`=400, `Unauthorized`=401, `PaymentRequired`=402, `Forbidden`=403, `NotFound`=404,
`MethodNotAllowed`=405, `NotAcceptable`=406, `ProxyAuthenticationRequired`=407, `RequestTimeout`=408,
`Conflict`=409, `Gone`=410, `LengthRequired`=411, `PreconditionFailed`=412, `ContentTooLarge`=413,
`URITooLong`=414, `UnsupportedMediaType`=415, `RangeNotSatisfiable`=416, `ExpectiationFailed`=417
(note gofi's spelling), `ImTeaPot`=418, `MisdirectedRequest`=421, `UnprocessableContent`=422,
`Locked`=423, `FailedDependency`=424, `TooEarly`=425, `UpgradeRequired`=426, `PreconditionRequired`=428,
`TooManyRequests`=429, `RequestHeaderFieldsTooLarge`=431, `UnavailableForLegalReasons`=451,
`InternalServerError`=500, `NotImplemented`=501, `BadGateway`=502, `ServiceUnavailable`=503,
`GatewayTimeout`=504, `HTTPVersionNotSupported`=505, `VariantAlsoNegotiates`=506,
`InsufficientStorage`=507, `LoopDetected`=508, `NotExtended`=510, `NetworkAuthenticationRequired`=511.

**Range / catch-all response fields** gofi also understands (use when you don't want a field per
status): `Informational` (1XX), `Success` (2XX), `Redirect` (3XX), `Err` (4XX **and** 5XX),
`Default` (anything). Resolution for a given code tries the exact-status field first, then a
matching range/`Err`/`Default` field. **Recommendation: declare exact per-status fields** (`Ok`,
`Created`, `PaymentRequired`, …) — that is what every example does and it is unambiguous.

> **Gotcha:** if you `Reply(999, ...)` or `Reply` with a status whose field is not declared in the
> schema (and no range/`Err`/`Default` catch-all exists), the response has no rules and delivery
> fails at request time (500). Always give each status you reply with a matching response field.

### 1.3 Full minimal schema + naming an anonymous body

Named response structs are strongly recommended (anonymous nested structs are painful to construct
at the reply site, though the `standalone`/`users`/`mount_advanced` examples show it is possible):

```go
type userOK struct {
    Body struct {
        ID   string `json:"id"`
        Name string `json:"name"`
    }
}

type getUserSchema struct {
    Request struct {
        Path struct {
            ID string `json:"id" validate:"required"`
        }
    }
    Ok       userOK
    NotFound apiError
}

type apiError struct {
    Body struct {
        Code    string `json:"code"`
        Message string `json:"message"`
    }
}
```

---

## 2. The smallest complete program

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
    Ok userOK
}

type userOK struct {
    Body struct {
        ID   string `json:"id"`
        Name string `json:"name"`
    }
}

func routes() mock.Routes {
    return mock.Group("/users",
        mock.Route("/:id", mock.GET(getUserSchema{}, func(m *mock.Method[getUserSchema]) {
            m.Info(mock.Operation{ID: "getUser", Summary: "Get a user", Tags: []string{"users"}})
            m.Default().ReplyFunc(http.StatusOK, func(s *getUserSchema) (any, error) {
                return userOK{Body: struct {
                    ID   string `json:"id"`
                    Name string `json:"name"`
                }{ID: s.Request.Path.ID, Name: "Ada"}}, nil
            })
        })),
    )
}

func main() {
    server, err := mock.New(mock.Config{
        Address: ":4000",
        Docs:    mock.Docs{Enabled: true, Title: "Users mock", Version: "1.0.0"},
    }, routes())
    if err != nil {
        log.Fatal(err) // configuration errors are accumulated; see §13
    }
    log.Fatal(server.Listen())
}
```

---

## 3. Route declarations: `Routes`, `Group`, `Route`, method constructors

Routes are **composable values**, not calls on a mutable router. Build them, pass them to
`mock.New` (or `Server.Mount`). A domain typically exposes a `func XxxRoutes() mock.Routes`.

### 3.1 `Group`, `Route`, `WithMiddleware`

```go
func Group(prefix string, routes ...Routes) Routes
func Route(pattern string, methods ...RouteMethod) Routes
func WithMiddleware(middleware DeliveryMiddleware, routes ...Routes) Routes
```

- **`Group(prefix, routes...)`** nests routes under a shared path prefix. Prefixes join with exactly
  one `/` regardless of leading/trailing slashes on either side. Groups nest arbitrarily.
- **`Route(pattern, methods...)`** declares one path pattern carrying one or more HTTP method
  operations. Two methods on the same `Route` (e.g. `GET` and `POST`) become **two independent gofi
  operations**. Multiple cases on one method are still **exactly one gofi registration**.
- **`WithMiddleware(mw, routes...)`** wraps routes so `mw` runs for every matched response beneath
  it. Nested `WithMiddleware` compose outer-to-inner (see §11 for ordering).
- A `nil` `Routes` or `nil` `RouteMethod` is a configuration error (accumulated, not a panic).

`Routes` and `RouteMethod` are **sealed interfaces** — only this package can implement them. You
cannot define your own route node types; use the provided constructors.

### 3.2 Method constructors

All are generic over the schema type `S`, inferred from the value you pass:

```go
func GET[S any](schema S, configure func(*Method[S])) RouteMethod
func POST[S any](schema S, configure func(*Method[S])) RouteMethod
func PUT[S any](schema S, configure func(*Method[S])) RouteMethod
func PATCH[S any](schema S, configure func(*Method[S])) RouteMethod
func DELETE[S any](schema S, configure func(*Method[S])) RouteMethod
func HEAD[S any](schema S, configure func(*Method[S])) RouteMethod
func OPTIONS[S any](schema S, configure func(*Method[S])) RouteMethod
func METHOD[S any](method string, schema S, configure func(*Method[S])) RouteMethod
```

- Pass the schema **by value** (`getUserSchema{}`) — this is only for generic inference. The library
  internally registers a `*S` pointer with gofi.
- The `configure` callback runs **exactly once at startup** (during `mock.New`/`Mount`), not per
  request. It declares cases; it is not a request handler. It must not be nil.
- `METHOD("REPORT", schema, cfg)` supports arbitrary/extension verbs. The token is upper-cased and
  trimmed; it must not be empty. (`CONNECT`/`TRACE` are not specially supported — use `METHOD` if
  you truly need them and test it.)

### 3.3 Path syntax and normalization

- Path parameters use gofi's **colon** syntax: `/users/:id`.
- Catch-all uses **star** syntax and must be the **last** segment: `/files/*path`.
- `{id}` curly-brace syntax is accepted as **input sugar** and normalized to `:id`. The canonical
  form used everywhere afterward (errors, inspection, OpenAPI) is the **colon/star** form.
- **The OpenAPI document uses colon/star syntax verbatim** (`/users/:id`, `/files/*path`) — the
  library deliberately does *not* rewrite to `{id}`. Do not expect `{id}` in the generated spec.
- Rejected at startup (configuration errors): empty parameter/catch-all names, duplicate parameter
  names within one pattern, catch-all not in last position, malformed `{...}` segments.

---

## 4. `Method[S]` builder API

Inside the `configure` callback you receive `m *mock.Method[S]`:

```go
func (m *Method[S]) Info(info Operation)               // operation metadata for docs/inspection
func (m *Method[S]) Case(name string) *CaseBuilder[S]  // add a named ordered case
func (m *Method[S]) Default() *CaseBuilder[S]           // add the final unconditional case
func (m *Method[S]) Use(middleware ...DeliveryMiddleware) // operation-scoped delivery middleware
func (m *Method[S]) ResponseFields(paths ...string)    // X-Mock-Fields allow-list for all cases
func (m *Method[S]) Fake(policy ...FakePolicy)          // default faker policy for all cases
```

`Operation` (metadata, all optional):

```go
type Operation struct {
    ID          string   // operationId in OpenAPI; must be globally unique if set
    Summary     string
    Description string
    Tags        []string // also used for focus filtering (§10)
    Deprecated  bool
    Hidden      bool     // excluded from the OpenAPI document
}
```

### 4.1 Case ordering and validation rules (enforced at startup)

- **`Case(name)`** cases are evaluated in **declaration order**; first full match wins.
- **`Default()`** is unconditional and, if present, **must be the last case**, and at most one may
  exist. (`Default()` has the fixed name `"default"`.)
- Any **unconditional case** (a `Default()`, or a `Case` with zero predicates) must be last —
  anything after it is unreachable and is a configuration error.
- An operation with **no cases** is a configuration error.
- **Duplicate case names** within one operation are a configuration error.
- Every case must set a reply (`Reply`/`ReplyFunc`/`ReplyResponse`) or it is a configuration error.
- An operation **without** a `Default()` is valid: if every case misses, the request falls through
  to the configured `Fallback`.

---

## 5. `CaseBuilder[S]` API

Returned by `Case`/`Default`. All methods return the builder so calls chain. Predicates and reply
config can be declared in any order.

### 5.1 Predicates (all ANDed, short-circuit in declaration order)

```go
func (c *CaseBuilder[S]) When(predicate func(*S) bool) *CaseBuilder[S]
func (c *CaseBuilder[S]) WhenE(predicate func(*S) (bool, error)) *CaseBuilder[S]
func (c *CaseBuilder[S]) WhenRequest(predicate func(*Request, *S) bool) *CaseBuilder[S]
```

- `When` — typed predicate over the bound schema pointer.
- `WhenE` — like `When` but may return an error. A predicate error **stops resolution** for that
  request (it does not merely advance to the next case) and becomes a 500-class `RuntimeError`.
- `WhenRequest` — predicate that also receives the raw `*Request` snapshot (§6) for patterns the
  typed schema can't express (repeated query/header values, raw bytes, unusual content types).
- All predicate kinds interleave in the exact order declared; each is ANDed; evaluation
  short-circuits on the first `false` or error.
- A case with **zero predicates** is unconditional (see §4.1 ordering rule).
- A predicate that panics is recovered and turned into a predicate `RuntimeError` (500-class), not a
  crash.

### 5.2 Replies (choose exactly one form per case)

```go
func (c *CaseBuilder[S]) Reply(status int, response any) *CaseBuilder[S]
func (c *CaseBuilder[S]) ReplyFunc(status int, response func(*S) (any, error)) *CaseBuilder[S]
func (c *CaseBuilder[S]) ReplyResponse(response func(*S) (ResponseValue, error)) *CaseBuilder[S]
```

- **`Reply(status, value)`** — static reply. `value` is the response wrapper struct matching the
  schema's response field for `status` (§1.2). `status` must be in `[100,599]`.
- **`ReplyFunc(status, fn)`** — build the reply value from the bound schema per request.
- **`ReplyResponse(fn)`** — build the entire `ResponseValue` (status + value + headers + delay) per
  request. **Mutually exclusive with this case's `Headers`/`Delay` builder methods** (declaring both
  is a configuration error, because `ReplyResponse` already owns those).
- `value` (or the returned `any`) may be a plain response wrapper, or a lazy faker recipe
  (`Faked`/`FakedWith`/`FakeList`/`FakeSlice`, §8) — the pipeline resolves the recipe to the concrete
  wrapper before delivery.
- A reply callback that returns an error, or panics, becomes a reply `RuntimeError` (500-class).

### 5.3 Case metadata / decoration

```go
func (c *CaseBuilder[S]) Delay(d time.Duration) *CaseBuilder[S]        // static, cancellation-aware
func (c *CaseBuilder[S]) Headers(headers http.Header) *CaseBuilder[S]  // static response headers
func (c *CaseBuilder[S]) Tags(tags ...string) *CaseBuilder[S]          // focus/doc tags
func (c *CaseBuilder[S]) ResponseFields(paths ...string) *CaseBuilder[S] // narrow op allow-list
func (c *CaseBuilder[S]) Fake(policy ...FakePolicy) *CaseBuilder[S]    // override op faker policy
```

- `Delay` must be non-negative. It is carried as data and is applied at delivery time, **after**
  middleware gets a chance to replace it; the wait respects request cancellation.
- `Headers` names must be non-empty. They are cloned; mutating your `http.Header` after declaration
  does not affect the frozen operation.

### 5.4 Complete case example

```go
mock.POST(createOrderSchema{}, func(m *mock.Method[createOrderSchema]) {
    m.Info(mock.Operation{ID: "createOrder", Tags: []string{"orders"}})

    m.Case("gold high-value order").
        When(func(s *createOrderSchema) bool { return s.Request.Query.Tier == "gold" }).
        When(func(s *createOrderSchema) bool { return s.Request.Header.Region == "eu" }).
        When(func(s *createOrderSchema) bool { return s.Request.Body.Total >= 100 }).
        Headers(http.Header{"X-Mock": []string{"true"}}).
        Delay(150 * time.Millisecond).
        Reply(http.StatusCreated, createOrderResponse{Body: order{ID: "ord_gold", DiscountApplied: true}})

    m.Default().Reply(http.StatusCreated, createOrderResponse{Body: order{ID: "ord_standard"}})
})
```

---

## 6. The raw request snapshot: `mock.Request`

`WhenRequest` predicates and `DeliveryContext` receive an immutable snapshot:

```go
type Request struct {
    Context context.Context   // request context (client-disconnect / shutdown cancellation)
    Method  string
    Path    string
    Query   url.Values        // preserves repeated query values
    Headers http.Header       // preserves repeated header values
    Cookies []*http.Cookie
    Body    []byte            // independent copy of the raw body
}
```

- The library captures **one snapshot per request** and owns independent copies of every byte slice
  and multi-value collection, so it is safe to read even from a delayed reply.
- Use it for things the typed schema flattens or omits: repeated query/header values, raw non-JSON
  bytes, unusual content types.
- Treat `Context` as read-only request data; do not use a held snapshot as a long-lived context.

```go
m.Case("two exact tags").
    WhenRequest(func(r *mock.Request, _ *searchSchema) bool {
        return slices.Equal(r.Query["tag"], []string{"go", "http"}) &&
            strings.Contains(r.Headers.Get("Accept"), "application/json")
    }).
    Reply(http.StatusOK, searchOK{Body: searchFixtures})
```

---

## 7. `ResponseValue`

```go
type ResponseValue struct {
    Status  int
    Value   any          // the response wrapper struct (or a resolved faker value)
    Headers http.Header
    Delay   time.Duration
}
```

Returned by `ReplyResponse`, seen and mutable via `DeliveryContext.Response` in middleware (§11).

---

## 8. Faker: opt-in realistic data generation

Backed by `github.com/go-faker/faker/v4`. **Off unless enabled.** Generation is **lazy per
request**; explicit non-zero values always win over generated ones.

### 8.1 Two modes + field selection

```go
type FakeMode string
const (
    FakeTagged     FakeMode = "tagged"     // only fields with a non-skip `faker` tag
    FakeZeroValues FakeMode = "zeroValues" // every eligible zero-valued field, tagged or not
)

func TaggedFields(options ...FakeOption) FakePolicy
func ZeroValues(options ...FakeOption) FakePolicy

func Only(fieldPaths ...string) FakeOption   // restrict eligible fields to exactly these
func Except(fieldPaths ...string) FakeOption // remove these from the eligible set
```

- Field paths in `Only`/`Except` use **exported Go field names** joined by `.`, e.g.
  `Only("Body.Profile.Email")` (NOT JSON names — contrast §9 response fields, which use JSON names).
- `faker:"-"` on a field is an **absolute skip**, always, in every mode.
- The `faker` tag spelling is exactly go-faker/v4's (e.g. `faker:"uuid_hyphenated"`, `faker:"email"`,
  `faker:"name"`, `faker:"oneof: a, b, c"`, `faker:"slice_len=5"`). This library does not define a
  second tag vocabulary.
- `Only`/`Except` paths are validated **at startup** against the response type: unknown, unexported,
  or paths appearing in both lists are configuration errors. Eligible fields whose type is
  unsupported (interface, func, chan, unsafe.Pointer, or containers thereof) are also rejected at
  startup.

### 8.2 Where a policy comes from — precedence (highest wins)

1. An explicit faker recipe wrapper (`Faked`/`FakedWith`/… with its own policies) — see §8.3.
2. The matched **case**'s `Fake(...)` policy.
3. The **operation**'s `m.Fake(...)` policy.
4. The **server** default `Config.Faker` (if `Enabled`).
5. No policy anywhere ⇒ no faker work at all.

A policy applies to a **plain `Reply` value too**, not only to explicit `Faked(...)` wrappers — so
`m.Fake(mock.TaggedFields())` + `Reply(200, userOK{...})` fills the tagged zero fields of that
static value.

> **CRITICAL GOTCHA:** if you set `Config.Faker.Enabled = true` you **must** also set
> `Config.Faker.Mode` (`mock.FakeTagged` or `mock.FakeZeroValues`). An enabled-but-empty mode makes
> every matched request fail at runtime ("unsupported fake mode"). There is no startup check for
> this specific case.

### 8.3 Lazy recipe constructors

```go
func Faked[T any](base T, policies ...FakePolicy) FakedValue[T]
func FakedWith[T any](override func(*T), policies ...FakePolicy) FakedValue[T]
func FakeList[T any](count int, override func(int, *T), policies ...FakePolicy) FakedValue[[]T]
func FakeSlice[R any, T any](base R, selectField func(*R) *[]T, count int, override func(int, *T), policies ...FakePolicy) FakedValue[R]
```

- `FakedValue[T]` is **opaque**; gofi only ever receives the resolved concrete `T`. Return it from
  `Reply`/`ReplyFunc` as the reply value.
- **`Faked(base, ...)`** — clone `base`, generate a fresh value of the same type, merge generated
  values into eligible zero fields of the clone. `base`'s non-zero fields always win.
- **`FakedWith(override, ...)`** — like `Faked` starting from a zero value, then runs `override(&v)`
  **last**. This is the **only** way to intentionally assign a real Go zero value (`false`, `0`,
  `""`, `nil`) after generation, because generation cannot distinguish "not supplied" from an
  intentional zero.
- **`FakeList(count, override, ...)`** — a fresh `[]T` of length `count`; each element generated
  independently, then `override(i, &elem)`.
- **`FakeSlice(base, selectField, count, override, ...)`** — clone `base R`, populate the one slice
  field returned by `selectField(&clone)` with `count` independently-generated `T`s, leave the rest
  of `base` untouched. `selectField` must return a non-nil pointer to a slice field **belonging to
  the clone** (validated).
- `count` must be in `[0, 10000]` (the upper bound is a safety limit).

```go
// tagged-field generation on a static value:
m.Default().Fake(mock.TaggedFields()).Reply(http.StatusOK, userOK{Body: User{Status: "active"}})

// intentional zero override:
m.Default().Reply(http.StatusOK, mock.FakedWith(func(v *userOK) {
    v.Body.Active = false // definitely false, not regenerated
    v.Body.Status = "active"
}, mock.ZeroValues()))

// a list of 3 users, each tagged-generated, all role=member:
m.Default().Reply(http.StatusOK, mock.FakeSlice(listUsersSchema{}.Ok,
    func(out *listOK) *[]User { return &out.Body.Users },
    3, func(i int, u *User) { u.Role = "member" }, mock.TaggedFields()))
```

### 8.4 Custom providers and custom engine

```go
type FakeProvider struct {
    Tag      string
    Provider func(reflect.Value) (any, error)
}

type StructFaker interface {
    Fill(target any, options FakeOptions) error
}

type FakerConfig struct {
    Enabled   bool
    Mode      FakeMode
    Options   FakeOptions
    Providers []FakeProvider // registered once at startup; process-global; conflicts rejected
    Engine    StructFaker     // nil = default go-faker/v4 adapter
}
```

- **Providers are process-global** (go-faker keeps a package-level registry). Registering the same
  tag twice — within one config or across the process — is a startup error, never a silent
  overwrite.
- **No deterministic seed promise** with the default engine (go-faker/v4 exposes no isolated
  per-engine source). For deterministic/domain-specific data, supply a custom `Engine`.
- Custom engines may run concurrently across requests; a panicking or erroring engine becomes a
  faker `RuntimeError` (500-class), never a crash.

### 8.5 Type support notes

Supported for generation: nested structs, pointers, slices, arrays, maps, `time.Time`, and
supported primitive kinds. `time.Time` is treated as an atomic leaf (its fields are unexported).
Pointer-to-struct fields are recursed into and allocated only if there is an eligible leaf beneath
them. Unsupported (interface/func/chan/unsafe.Pointer) eligible fields are rejected at startup.

---

## 9. Response-field patching: `X-Mock-Fields`

Lets a trusted caller override selected **response body** fields via a request header, without a new
case per combination. **Opt-in, trusted-local-only.**

### 9.1 Enable + allow-list

```go
// server-level enable:
mock.Config{ ResponseFields: mock.ResponseFields{Enabled: true} } // default header X-Mock-Fields, 8 KiB max

// operation allow-list (applies to all cases):
m.ResponseFields("code", "trace_id", "profile.plan")
// case allow-list narrows the operation's (intersection):
m.Default().ResponseFields("profile.plan").Reply(...)
```

```go
type ResponseFields struct {
    Enabled  bool
    Header   string // default "X-Mock-Fields" (canonicalized)
    MaxBytes int    // default 8192
}
```

### 9.2 Semantics

- Disabled globally ⇒ the header is ignored entirely.
- The header value is exactly **one JSON object**. Allowed fields patch the response wrapper's
  **`Body`** only.
- **Paths use response JSON names** (from `json:` tags) with dot notation for nested objects
  (`profile.plan`) — contrast §8 faker paths, which use Go field names.
- `"*"` in the allow-list permits any declared body field (trusted local use).
- Operation allow-list ∩ case allow-list is the effective set. `"*"` on one side yields the other
  side; both `"*"` ⇒ allow all.
- Only **object bodies** are patchable (v1). The response wrapper must have an exported `Body`
  struct field. Whole-list replacement is not supported.
- Value types are enforced by decoding into the destination Go field: `null` on a pointer field
  sets nil; `false`/`0`/`""`/arrays/objects all work. A value that cannot decode into the field's
  type, a field not declared on the body, a field not allow-listed, malformed JSON, an oversized
  header, or the header appearing more than once ⇒ **HTTP 400** (a clear client error).
- The header **cannot** change status, response headers, delay, behavior, or any field outside
  `Body`. The response is cloned before patching, so one request never mutates another's fixture.
- **Startup path validation (precise rule):** an allow-list path is validated as a real JSON field
  path on the `Body` of the **case's static `Reply` value type**. A **case-level** allow-list is
  checked against that case's body; an **operation-level** allow-list is checked against **each**
  static-`Reply` case that does *not* override it. Therefore an operation-level allow-list must only
  contain fields that exist on the body of **every** such case — if different cases return
  differently-shaped bodies, put the allow-list on each case instead. (Validation is skipped for
  `ReplyFunc`/`ReplyResponse` cases, whose body type is not statically known; bad paths on those
  surface as a runtime 400 when the header is used.)
- `Config.Production = true` **rejects** `ResponseFields.Enabled` at startup.
- The decoded object is also exposed to delivery middleware as `DeliveryContext.Fields`.

```bash
curl localhost:4000/users/42 -H 'X-Mock-Fields: {"name":"Grace","active":false,"profile":{"plan":"enterprise"}}'
```

---

## 10. Focus (local-development case/operation filtering)

```go
mock.Config{ Focus: []string{"checkout", "declined-card"} }
```

- If `Focus` is non-empty, only operations/cases whose `Tags` intersect it are compiled.
- **Any-match rule**: an operation whose own `Info.Tags` match focus is kept whole; otherwise only
  its focus-matching cases are kept, **plus its trailing `Default()`** (if any) as a safety net.
- An operation left with **zero** matching cases is dropped entirely (never registered invalid).
- A `FocusWarning` package hook fires once when focus is active (also surfaced via `Hooks.Warning`).
- `Config.Production = true` **rejects** a non-empty `Focus` at startup.

---

## 11. Delivery middleware

Runs **after a case+response resolve but before the response is written** — the useful point for
mock-specific post-processing. You never need to know gofi/fasthttp to write one.

```go
type DeliveryMiddleware func(*DeliveryContext, DeliveryNext) error
type DeliveryNext func(*DeliveryContext) error

type DeliveryContext struct {
    Request   *Request        // the raw snapshot
    Operation OperationMatch  // Method, Pattern, ID, Tags
    Case      CaseMatch       // Name, Tags
    Response  *ResponseValue  // mutable: change status/value/headers/delay before delivery
    Fields    map[string]any  // decoded X-Mock-Fields object, if any
}
```

### 11.1 Installing middleware — three scopes

```go
// global (every matched response), in declaration order:
mock.Config{ Middleware: []mock.DeliveryMiddleware{observe} }

// group scope, via WithMiddleware (composes outer-to-inner):
mock.WithMiddleware(paymentBehavior, mock.Group("/payments", ...))

// operation scope:
mock.POST(schema{}, func(m *mock.Method[schema]) { m.Use(opBehavior); /* cases */ })
```

### 11.2 Exact execution order

```
global middleware (Config.Middleware, in order)
  -> outer WithMiddleware group middleware
  -> inner WithMiddleware group middleware
  -> operation middleware (m.Use, in order)
  -> built-in behavior middleware (if Config.Behaviors configured)
  -> final delivery (gofi validation + write)
```

### 11.3 Middleware contract

Each middleware must **either** call `next(ctx)` **or** take terminal ownership (below). Returning
without doing either is a runtime error. Calling `next` more than once, or after taking terminal
ownership, is a runtime error. A panicking middleware is recovered into a middleware `RuntimeError`.
To mutate the response normally: change `ctx.Response.*` then call `next(ctx)` — gofi still validates
and serializes it.

### 11.4 Terminal methods (take ownership of the response; do **not** call `next`)

```go
func (c *DeliveryContext) Wait(duration time.Duration) error  // sleep, cancellation-aware (not terminal)
func (c *DeliveryContext) SendRaw(status int, headers http.Header, body []byte) error
func (c *DeliveryContext) CloseConnection() error
func (c *DeliveryContext) Hang() error
```

- **`SendRaw`** writes bytes directly, **bypassing gofi response-schema validation** — for
  intentionally malformed/off-contract output under test. (Mutating `ctx.Response.Value` + `next`
  keeps validation.)
- **`CloseConnection`** resets the connection with no HTTP response (client sees a connection error).
- **`Hang`** holds the connection open until the client disconnects or the server shuts down.
- **`Wait`** is a cancellation-aware sleep and is **not** terminal (you still call `next` after).
- Terminal ownership is single-shot; a second terminal call, or ordinary delivery after terminal, is
  an error.

### 11.5 `HeaderBehavior` helper

```go
func HeaderBehavior(name string, middleware DeliveryMiddleware) DeliveryMiddleware
```

Runs `middleware` only when the `X-Mock-Behavior` header contains the directive `name`; otherwise
calls `next`. Unknown/malformed directives fail open (pass through). Each named directive is claimed
at most once per request.

### 11.6 Example: corrupt-JSON middleware

```go
func corruptJSON(ctx *mock.DeliveryContext, next mock.DeliveryNext) error {
    if ctx.Request.Headers.Get("X-Debug-Corrupt") == "1" {
        return ctx.SendRaw(http.StatusOK,
            http.Header{"Content-Type": []string{"application/json"}},
            []byte(`{"broken":`))
    }
    return next(ctx)
}
// install: mock.WithMiddleware(corruptJSON, routes...) or Config.Middleware / m.Use.
```

---

## 12. Server lifecycle and mounting

```go
func New(config Config, routes ...Routes) (*Server, error)

func (s *Server) Listen() error                              // bind Config.Address, block
func (s *Server) Start() (Address, error)                    // bind (ephemeral if none), serve in background, return actual addr
func (s *Server) Close(ctx context.Context) error            // idempotent, context-aware shutdown
func (s *Server) ServeError() error                          // last unexpected background serve error (nil after clean close)
func (s *Server) Test(opts gofi.TestOptions) (*gofi.InjectResponse, error) // in-memory request injection, no socket
func (s *Server) Mount(router gofi.Router, options ...MountOption) error
func (s *Server) OpenAPISpec(opts ...gofi.DocsOptions) gofi.Docs
func (s *Server) ResetBehaviorState()                        // clear in-memory retry counters
func (s *Server) Inspect() Inspection                        // read-only snapshot (§15)

type Address string // e.g. "127.0.0.1:52345"; build client URLs as "http://" + string(addr)
```

- **`New`** normalizes config, validates+freezes routes, registers everything, and returns a fully
  built server **or a joined error** — never a half-configured server. It never binds a socket.
- **`Listen`** is for long-running processes; **`Start`** is for tests (bind ephemeral port with
  `Address: ":0"` or empty, get the real address back). Double `Start`/`Listen`, or `Start` after
  `Close`, returns an error; `Close` before start and repeated `Close` are safe no-ops.
- **Standalone mode** sets gofi's `MethodNotAllowed: false`, so an unknown **method** on a known
  path reaches the fallback (like an unknown path) rather than returning gofi's built-in 405.

### 12.1 In-memory testing (no socket): `Server.Test`

Use `Server.Test` to inject a request through the **full standalone pipeline** and record the
response, with **no socket and no `Start`/`Listen`**. It exercises exactly what a live request would:
gofi schema binding/validation, ordered case matching, fallback on miss (**including method-miss**,
since standalone mode disables gofi's 405), faker, response-field patching, delivery middleware, and
behaviors. It reuses gofi's `TestOptions`/`InjectResponse` shapes and works before start / after
close:

```go
server, err := mock.New(mock.Config{ /* ... */ }, routes())
if err != nil { /* handle */ }

resp, err := server.Test(gofi.TestOptions{
    Method:  http.MethodGet,
    Path:    "/users/42",                       // concrete path
    Query:   map[string]string{"expand": "profile"},
    Headers: map[string]string{"X-Scenario": "declined"},
    Cookies: []http.Cookie{{Name: "session_id", Value: "abc"}},
    Body:    strings.NewReader(`{"amount":100}`), // io.Reader
})
// resp.StatusCode int, resp.HeaderMap http.Header, resp.Body []byte
```

`gofi.TestOptions` / `gofi.InjectResponse`:

```go
type TestOptions struct {
    Path    string; Method string
    Query   map[string]string
    Paths   map[string]string // optional path-param substitution (or put the concrete value in Path)
    Headers map[string]string
    Cookies []http.Cookie
    Body    io.Reader
}
type InjectResponse struct { StatusCode int; HeaderMap http.Header; Body []byte }
```

This is the recommended unit-test path. `Server.Start()` + a real `http.Client` (ephemeral loopback
port) remains available when you want to exercise the actual socket/transport (e.g. connection-reset
or hang behaviors, which require a real connection). There is **no** `Server.Router()`/`Handler()`
accessor — use `Test` (socket-free) or `Start` (real socket).

### 12.2 Mounting into an existing gofi router

```go
func WithGlobalFallback() MountOption
```

- `Mount` registers the compiled operations onto a caller-owned `gofi.Router`. **`Mount` never
  closes the host router** — lifecycle stays the caller's.
- By default, only **registered-route case misses** reach the mock fallback; the host keeps owning
  all unrelated 404/405 handling.
- `WithGlobalFallback()` additionally installs the mock fallback as global 404/405 handling on the
  host router. Opt in only when you want the mock fallback to own those misses too.

```go
server, _ := mock.New(mock.Config{...}, routes())
host := gofi.NewFasthttpServer()
_ = server.Mount(host.Router(), mock.WithGlobalFallback())
log.Fatal(host.Listen(":4000"))
```

---

## 13. Fallbacks and the single-upstream proxy

```go
type Fallback interface{ Serve(req *Request, c gofi.Context) error }
type FallbackFunc func(req *Request, c gofi.Context) error

func NotFound(body any) Fallback                            // local 404 JSON, no network
func CustomFallback(fn FallbackFunc) Fallback
func Proxy(target string, options ...ProxyOption) Fallback // faithful single-upstream proxy
```

- `Config.Fallback` **defaults** to a safe local 404 (`{"error":"no mock matched this request"}`). A
  mock server without a configured fallback never dials out.
- The **same** fallback handles: unknown route, unknown method (standalone), a registered-route case
  miss, and (opt-in) a request-validation miss (§14).
- A fallback runs **only for misses**, never for a matched case; faker, response fields, delivery
  middleware, and behaviors do **not** run on a fallback path.

### 13.1 `Proxy`

```go
func WithProxyTimeout(d time.Duration) ProxyOption      // default 30s; tighter of this / request deadline wins
func WithProxyHostPreserved() ProxyOption               // forward inbound Host instead of upstream host
var ProxyFailure = func(target string, cause error) {}  // observability hook; default no-op
```

- **`target`** must be an absolute `http`/`https` URL with a host and **no** userinfo/query/fragment.
  `Proxy` **panics on an invalid target** (like `regexp.MustCompile`) — a target is fixed config, not
  user input. Validate/parse it yourself first if it comes from untrusted input.
- Forwards method, path (original escaping preserved), raw query, body, and end-to-end headers, both
  directions. Strips standard hop-by-hop headers and any header named by a `Connection` token.
  Preserves multi-value headers (`Set-Cookie`) and binary bodies.
- Host header defaults to the upstream host; `WithProxyHostPreserved()` forwards the inbound Host.
- On dial/TLS/timeout/disconnect failure: returns a stable **502 `bad gateway`** with no upstream
  detail leaked to the client; the cause is delivered to `ProxyFailure` for logging.
- Reuses one long-lived `fasthttp.HostClient`. Buffered (not streaming) — fine for dev/test, not for
  huge downloads. No self-target loop detection (pointing a server's proxy at itself just yields a
  502).

```go
mock.Config{ Fallback: mock.Proxy("https://staging-api.example.com") }
```

**Partial-mock pattern:** declare only the exceptional case(s) and **omit `Default()`** — every
non-matching ordinary request then falls through to the proxy.

---

## 14. `Config` — every field

```go
type Config struct {
    Address               string                 // bind addr for Listen (":4000"); Start uses ephemeral unless set
    BasePath              string                 // joined in front of every route pattern
    Fallback              Fallback               // nil ⇒ safe local 404
    Docs                  Docs                   // OpenAPI + docs UI; disabled by default
    Behaviors             map[string]Behaviors   // prefix -> fault behaviors; nil/empty disables (§16)
    BehaviorHeader        string                 // control header; empty ⇒ "X-Mock-Behavior"
    BehaviorSessionHeader string                 // optional: scope retry state by this header
    Middleware            []DeliveryMiddleware    // global delivery middleware, in order
    ResponseFields        ResponseFields          // X-Mock-Fields patching; disabled by default (§9)
    Faker                 FakerConfig             // server-default fake policy; disabled by default (§8)
    Focus                 []string                // local-dev case/op filtering (§10)
    Production            bool                    // reject unsafe request-controlled features
    ValidationErrors      ValidationErrorPolicy   // what happens on schema-validation failure
    Hooks                 Hooks                   // warning/decision/error observability (§17)
}
```

### 14.1 `ValidationErrorPolicy`

```go
const (
    ValidationErrorReturn   ValidationErrorPolicy = iota // default: return gofi's validation error (→ 400)
    ValidationErrorFallback                              // treat request-validation failure as a miss → Fallback
)
```

- **`ValidationErrorReturn`** (default): a request that fails schema validation gets a clear **400**.
  (The library explicitly maps gofi request-validation failures to 400; gofi's own default handler
  would otherwise surface an unclassified 500.)
- **`ValidationErrorFallback`**: a **request**-validation failure (bad/missing client input) is
  routed to the `Fallback` instead — useful for partial mocking (proxy through inputs your mock
  schema doesn't recognize). Programming/configuration errors are **not** rerouted.

### 14.2 Production safety

`Config.Production = true` rejects, at startup, with an accumulated error naming each field:

- non-empty `Focus`
- non-empty `Behaviors`
- `ResponseFields.Enabled`

These are the request-controlled, trusted-local-only features. Ship production configs with
`Production: true` to fail fast if any slipped in.

---

## 15. Inspection

```go
func (s *Server) Inspect() Inspection
```

Returns a read-only snapshot: `Operations` (method/pattern/id/summary/tags/deprecated/hidden + each
`Cases` name/tags/isDefault), `Focus` (active/selectors/excludedOps/production), `Fallback`
(`"none"|"proxy"|"custom"`), `Docs` (enabled/path/specPath), and `Unsafe`
(responseFields/behaviors/focus booleans). Safe to call concurrently.

---

## 16. Built-in fault behaviors

Header-triggered fault simulation for matched responses, configured per **request path prefix**.
**Opt-in, trusted-local-only.** Behaviors change *delivery*, never *which case matched*.

```go
type Behaviors struct {
    Failure *SyntheticFailure  // default failure payload for this prefix
    Delay   *DelayBehavior
    Timeout *TimeoutBehavior
    Reset   *ResetBehavior
    Flaky   *FlakyBehavior
    Retry   *RetryBehavior
}
```

Enable by mapping a path prefix to a `Behaviors`:

```go
mock.Config{
    BehaviorSessionHeader: "X-Mock-Session", // optional: scopes retry state
    Behaviors: map[string]mock.Behaviors{
        "/payments": {
            Delay:   &mock.DelayBehavior{Default: 500 * time.Millisecond, Max: 5 * time.Second},
            Timeout: &mock.TimeoutBehavior{Mode: mock.TimeoutClose, After: 5 * time.Second},
            Reset:   &mock.ResetBehavior{},
            Flaky:   &mock.FlakyBehavior{Rate: 0.1},
            Retry:   &mock.RetryBehavior{Count: 2},
        },
    },
}
```

### 16.1 Behavior types

```go
type DelayBehavior   struct{ Default, Max time.Duration }        // Max=0 means unbounded
type TimeoutBehavior struct{ Mode TimeoutMode; After time.Duration }
type ResetBehavior   struct{}
type FlakyBehavior   struct{ Rate float64; Failure *SyntheticFailure; Random RandomSource }
type RetryBehavior   struct{ Count int; Failure *SyntheticFailure }
type SyntheticFailure struct{ Status int; Headers http.Header; Value any } // Status 0 ⇒ 503; Value nil/[]byte/string/JSON

type TimeoutMode string
const ( TimeoutHang TimeoutMode = "hang"; TimeoutClose TimeoutMode = "close" )

type RandomSource interface{ Float64() float64 } // inject for deterministic flaky tests
```

### 16.2 Triggering via `X-Mock-Behavior` (default header)

The caller sets the control header; the directive only fires if that behavior is configured for the
matched path prefix. Directives (comma-separated; first configured one wins):

| Directive     | Effect                                                                    |
| ------------- | ------------------------------------------------------------------------- |
| `delay`       | replace the resolved delay with the configured default                    |
| `delay=2000`  | delay this many **milliseconds** (clamped to `Max`)                       |
| `timeout`     | hang, or close after `After`, per `TimeoutBehavior.Mode`                  |
| `reset`       | connection reset, no HTTP response                                        |
| `flaky`       | fail with configured rate                                                 |
| `flaky=0.3`   | fail with this probability `[0,1]`                                        |
| `retry`       | fail the first `Count` attempts, then deliver                            |
| `retry=2`     | fail the first N attempts, then deliver                                   |

- **Longest matching configured prefix wins** (segment-aware; `"/"` matches everything).
- Malformed/unknown/disabled directives **fail open** (normal delivery).
- Behaviors run only for **matched** responses, never for proxied/fallback traffic.
- **Retry state** is per server, keyed by method + route pattern + optional `BehaviorSessionHeader`
  value. Clear it with `Server.ResetBehaviorState()`.
- `Config.Production = true` rejects any configured `Behaviors`.

---

## 17. Docs & OpenAPI

```go
type Docs struct {
    Enabled  bool
    Title    string
    Version  string
    Path     string             // docs UI path; default "/docs"
    SpecPath string             // OpenAPI JSON path; default Path + "/q/openapi"
    UI       DocsUI             // which bundled UI template
    Gofi     *gofi.DocsOptions  // advanced escape hatch; used verbatim if set (other fields ignored)
}

const ( DocsUISwagger DocsUI = iota; DocsUIScalar; DocsUIRedocly; DocsUIRapiDoc; DocsUIStoplight )
```

- Enable with `Docs{Enabled: true, Title: ..., Version: ...}`. UI at `Path` (`/docs`), spec JSON at
  `SpecPath` (`/docs/q/openapi`).
- The OpenAPI paths use **colon/star** syntax verbatim (`/payments/:id`), not `{id}`.
- The spec is generated **only from schemas** — dynamic reply/predicate callbacks are never executed
  to infer shapes or examples.
- `Info.Hidden` operations are excluded from the spec.
- A docs path that collides with a registered mock route is a startup error.
- `Server.OpenAPISpec(...)` returns the document programmatically regardless of `Docs.Enabled`.

---

## 18. Observability hooks

```go
type Hooks struct {
    Warning  func(string)         // startup warnings (e.g. focus active)
    Decision func(DecisionEvent)  // routing/behavior decisions
    Error    func(*RuntimeError)  // request-time failures
}

type DecisionEvent struct { Kind DecisionKind; Request DecisionRequest; Operation OperationMatch; Case CaseMatch; Detail string }
type DecisionKind string
const ( DecisionMatch DecisionKind = "match"; DecisionFallback DecisionKind = "fallback"; DecisionBehavior DecisionKind = "behavior" )
```

- All hooks are optional (nil ignored) and are invoked with panic-recovery (a panicking hook cannot
  break request handling).
- Defaults avoid logging bodies, authorization headers, cookies, or `X-Mock-Fields` payloads — if you
  add logging in a hook, keeping secrets out of logs is your responsibility.

---

## 19. Error model

### 19.1 `ConfigurationError` (startup)

```go
type ConfigurationError struct { Method, Pattern, Case, Field, Message string }
```

- All configuration problems found during `New`/`Mount` are **accumulated** and returned together
  via `errors.Join` — fix everything in one pass. Always check `New`'s error.

### 19.2 `RuntimeError` (request-time) + `ErrorKind`

```go
type RuntimeError struct { Kind ErrorKind; Operation OperationMatch; Case CaseMatch; Err error }
// func (e *RuntimeError) Unwrap() error

type ErrorKind string
const (
    ErrorConfiguration ErrorKind = "configuration"
    ErrorValidation    ErrorKind = "request_validation" // → 400 "invalid request"
    ErrorPredicate     ErrorKind = "predicate"          // → 500
    ErrorReply         ErrorKind = "reply"              // → 500
    ErrorFaker         ErrorKind = "faker"              // → 500
    ErrorFieldOverride ErrorKind = "response_fields"    // → 400 "invalid response field override"
    ErrorMiddleware    ErrorKind = "middleware"         // → 500
    ErrorUpstream      ErrorKind = "upstream"           // → 502 "bad gateway"
)
```

Client-facing status/message is stable and leaks no internals; the full `*RuntimeError` (with
operation/case identity, `Unwrap`-able cause) is delivered to `Hooks.Error`.

---

## 20. Exact request/response pipeline (authoritative order)

For every incoming request to a registered method+path:

1. gofi selects the operation by method/path (static > parameter > catch-all precedence).
2. gofi binds + validates the operation schema (`ValidateAndBind[S]`, once per request).
   - On validation failure: 400 by default, or `Fallback` if `ValidationErrorFallback` and it's a
     request-validation failure.
3. Cases run in declaration order; each case's predicates are ANDed and short-circuit. First full
   match wins. (Predicate error/panic ⇒ stop, 500-class `RuntimeError`.)
4. If no case matches ⇒ `Fallback`. (Faker/fields/middleware/behaviors do **not** run.)
5. Matched case resolves a `ResponseValue`; the response value is **deep-cloned** (fixtures are never
   mutated across requests).
6. Faker policy (if any) resolves the value.
7. `X-Mock-Fields` patch (if enabled and header present) applies to the cloned body.
8. Delivery middleware chain: global → outer group → inner group → operation → behavior.
9. Final delivery: apply the (possibly middleware-adjusted) delay (cancellation-aware), set static
   headers, `c.Send(status, value)` (gofi validates + serializes) — unless a middleware took
   terminal ownership (`SendRaw`/`CloseConnection`/`Hang`).

For an unregistered method+path: gofi's terminal 404 is intercepted and handed to `Fallback`.

---

## 21. Concurrency & immutability guarantees

- The route registry is mutable **only** while builders run at startup; after `New`/`Mount` it is
  frozen and safe for concurrent reads.
- Static response bodies/headers/byte slices are cloned before any mutable stage; one request can
  never observe or mutate another's fixture (proven under `-race`).
- Dynamic reply callbacks, `WhenRequest` predicates, custom faker engines, and delivery middleware
  **may run concurrently** across requests. Any shared mutable state **you** put inside them is
  **your** responsibility to synchronize.
- `Delay`/`Wait` are cancellation-aware (honor client disconnect / server shutdown).

---

## 22. Exhaustive gotcha checklist (read before shipping)

1. **Import alias required**: `import mock "github.com/michaelolof/gofi-proxy-mocker"`.
2. **Reply status must have a matching schema response field** (exact name like `Ok`/`PaymentRequired`,
   or a range/`Err`/`Default` field). Otherwise delivery fails at runtime.
3. **Reply value must be the response wrapper struct** for that status (with `Body`/`Header`/`Cookie`
   sub-structs) — not a bare `map`. gofi rejects non-struct response objects.
4. **`Default()` must be last, at most one.** Any unconditional case (incl. a predicate-less `Case`)
   must be last; later cases are unreachable ⇒ startup error.
5. **`Config.Faker.Enabled = true` requires `Config.Faker.Mode`** set — empty mode fails matched
   requests at runtime.
6. **Faker paths use Go field names** (`Body.Profile.Email`); **response-field paths use JSON names**
   (`profile.email`). Do not mix them up.
6a. **Operation-level `ResponseFields` are validated against *every* static-`Reply` case's body.** If
    cases return differently-shaped bodies, an operation-level allow-list with a field missing on one
    of them is a **startup error** — put the allow-list on each case instead (see §9.2).
7. **`faker:"-"` is an absolute skip**; explicit non-zero values always win. Use `FakedWith` to force
   an intentional zero/false/nil after generation.
8. **`ReplyResponse` is mutually exclusive with `Headers`/`Delay`** on the same case (startup error).
9. **`Proxy(target)` panics on a bad/relative/userinfo/query target** — it's fixed config, not user
   input.
10. **Response fields, behaviors, focus are trusted-local-only** and are rejected under
    `Config.Production = true`. Enable `Production` in prod configs to fail fast.
11. **Delivery middleware must call `next` or take terminal ownership** exactly once — never both,
    never neither, never `next` twice.
12. **`SendRaw` bypasses response validation on purpose**; mutate `ctx.Response.Value` + `next` to keep
    validation.
13. **OpenAPI uses colon/star paths** (`/users/:id`), never `{id}`.
14. **Behaviors need both** a configured prefix in `Config.Behaviors` **and** the matching
    `X-Mock-Behavior` directive; unconfigured/unknown directives fail open.
15. **Partial mocking = omit `Default()` + set `Config.Fallback = mock.Proxy(...)`.**
16. **`Mount` never closes the host router**, and by default does not touch host 404/405 — use
    `WithGlobalFallback()` to opt in.
17. **Always check `New`'s returned error** — it is an accumulated report of every config problem.
18. **`Start` returns an ephemeral `Address`** when `Address` is `":0"`/empty; build URLs with
    `"http://" + string(addr)`.
19. **Predicate/reply/faker/middleware panics are recovered** into 500-class `RuntimeError`s (not
    crashes), but you still shouldn't panic in callbacks.
20. **Header field JSON names**: request header schema fields use the lower-case header name in the
    `json` tag (e.g. `json:"x-scenario"`); gofi matches headers case-insensitively.

---

## 23. Canonical end-to-end example (the acceptance app)

Declare the exceptional response locally, generate a trace id, patch an allowed field, add retry
faults, and proxy everything else — using only the public API:

```go
package acceptanceapp

import (
    "net/http"

    mock "github.com/michaelolof/gofi-proxy-mocker"
)

type paymentError struct {
    Code    string `json:"code" faker:"-"`
    TraceID string `json:"trace_id" faker:"uuid_hyphenated"`
}

type paymentDeclined struct {
    Body paymentError `validate:"required"`
}

type createPaymentSchema struct {
    Request struct {
        Path struct {
            ID string `json:"id" validate:"required"`
        }
        Header struct {
            Scenario string `json:"x-scenario"`
        }
    }
    PaymentRequired paymentDeclined // 402
}

func Routes() mock.Routes {
    return mock.Group("/payments",
        mock.Route("/:id",
            mock.POST(createPaymentSchema{}, func(m *mock.Method[createPaymentSchema]) {
                m.Info(mock.Operation{ID: "createPayment", Tags: []string{"payments"}})
                m.ResponseFields("code", "trace_id")
                m.Case("declined-card").
                    When(func(s *createPaymentSchema) bool { return s.Request.Header.Scenario == "declined" }).
                    Fake(mock.TaggedFields()).
                    Reply(http.StatusPaymentRequired, paymentDeclined{Body: paymentError{Code: "card_declined"}})
                // no Default() ⇒ every other payment request reaches the upstream proxy
            }),
        ),
    )
}

func New(upstreamURL string) (*mock.Server, error) {
    return mock.New(mock.Config{
        Address:               ":0",
        Fallback:              mock.Proxy(upstreamURL),
        Docs:                  mock.Docs{Enabled: true, Title: "Payments mock", Version: "1.0.0"},
        ResponseFields:        mock.ResponseFields{Enabled: true},
        BehaviorSessionHeader: "X-Mock-Session",
        Behaviors:             map[string]mock.Behaviors{"/payments": {Retry: &mock.RetryBehavior{Count: 2}}},
    }, Routes())
}
```

Observable behavior of the above:

- `POST /payments/123` with `X-Scenario: declined` → local **402** with `code:"card_declined"` and a
  freshly generated `trace_id`.
- `POST /payments/123` without that scenario, or any other method/path → **proxied** to the upstream
  unchanged.
- `X-Mock-Behavior: retry` with `X-Mock-Session: acc-1` → **503, 503, then 402** (fails twice, then
  delivers the mock).
- `X-Mock-Fields: {"code":"insufficient_funds"}` → the allowed `code` field is overridden in the
  mock response.
- `GET /docs` → Swagger UI; `GET /docs/q/openapi` → the spec, with the path shown as `/payments/:id`.

---

## 24. Where to look in the source (map)

| Concern | File |
| --- | --- |
| Package overview | `doc.go` |
| `Routes`/`Group`/`Route`/`WithMiddleware` | `routes.go` |
| Method constructors, `Method[S]`, `CaseBuilder[S]`, freeze/validation | `method.go` |
| Registry, path join/normalize, focus, freeze | `registry.go` |
| Raw request snapshot | `request.go` |
| `ResponseValue`, resolver, delay | `response.go` |
| `Config`, `ResponseFields`, behavior types | `config.go` |
| `Server`, `New`, lifecycle, `Mount` | `server.go` |
| gofi adapter, handler, pipeline wiring | `gofi.go` |
| `Fallback`, `NotFound`, `CustomFallback` | `fallback.go` |
| `Proxy`, header stripping, 502 mapping | `proxy.go` |
| Faker: policies, recipes, merge, providers | `faker.go` |
| Response-field patching | `fields.go` |
| Delivery middleware + terminal controls | `delivery.go` |
| Built-in behaviors | `behaviors.go` |
| Docs/OpenAPI | `docs.go` |
| Errors, hooks, decision events | `errors.go` |
| Inspection | `inspect.go` |
| Runnable examples | `examples/` |
| Deep-dive guides | `docs/` (faker, response-fields, middleware, behaviors, openapi, security, migration) |
```
