package mock

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/michaelolof/gofi"
)

// Operation describes an HTTP operation for documentation and inspection.
type Operation struct {
	ID          string
	Summary     string
	Description string
	Tags        []string
	Deprecated  bool
	Hidden      bool
}

// RouteMethod is one HTTP method's declaration for a Route: a schema plus
// its ordered cases. The unexported compile method seals the interface and
// turns the declaration into a frozen operationDefinition.
type RouteMethod interface {
	compile(ctx methodContext) (operationDefinition, error)
}

type methodValue[S any] struct {
	method    string
	schema    S
	configure func(*Method[S])
}

func (v methodValue[S]) compile(ctx methodContext) (operationDefinition, error) {
	if v.configure == nil {
		return operationDefinition{}, configErr(v.method, ctx.pattern, "", "configure callback must not be nil")
	}
	m := &Method[S]{}
	v.configure(m)
	def, err := m.freeze(ctx, v.method, v.schema)
	if err != nil {
		return operationDefinition{}, err
	}

	// Built here, not inside Method[S].freeze: this is the one place S is
	// still known by the compiler, and gofi.ValidateAndBind[S] needs that
	// compile-time type parameter. Everything else about resolution stays
	// framework-agnostic; only binding needs gofi at all.
	def.newSchema = func() any { return new(S) }
	def.bind = func(c gofi.Context) (any, error) {
		return gofi.ValidateAndBind[S](c)
	}

	return def, nil
}

// GET declares a GET operation. schema is a value only for clean generic
// inference; the compiled operation always binds a pointer.
func GET[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodGet, schema: schema, configure: configure}
}

func POST[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodPost, schema: schema, configure: configure}
}

func PUT[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodPut, schema: schema, configure: configure}
}

func PATCH[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodPatch, schema: schema, configure: configure}
}

func DELETE[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodDelete, schema: schema, configure: configure}
}

func HEAD[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodHead, schema: schema, configure: configure}
}

func OPTIONS[S any](schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: http.MethodOptions, schema: schema, configure: configure}
}

// METHOD declares an operation for an arbitrary HTTP method token (e.g. an
// extension verb). The token is upper-cased and must not be empty.
func METHOD[S any](method string, schema S, configure func(*Method[S])) RouteMethod {
	return methodValue[S]{method: strings.ToUpper(strings.TrimSpace(method)), schema: schema, configure: configure}
}

// Method configures one HTTP operation: its documentation info, its ordered
// cases, and its operation-level middleware/response-fields/faker policy.
// The configure callback passed to GET/POST/... receives one of these and
// runs exactly once, during registry construction.
type Method[S any] struct {
	info           Operation
	cases          []*CaseBuilder[S]
	middleware     []DeliveryMiddleware
	responseFields []string
	fakerPolicies  []FakePolicy
}

func (m *Method[S]) Info(info Operation) {
	m.info = info
}

// Case starts a new named, ordered case. Predicates and a reply are added
// through the returned builder.
func (m *Method[S]) Case(name string) *CaseBuilder[S] {
	c := &CaseBuilder[S]{name: name}
	m.cases = append(m.cases, c)
	return c
}

// Default starts the operation's unconditional fallback case. It must be
// the last case added, and at most one may exist.
func (m *Method[S]) Default() *CaseBuilder[S] {
	c := &CaseBuilder[S]{name: "default", isDefault: true}
	m.cases = append(m.cases, c)
	return c
}

// Use adds operation-level delivery middleware, run after every group
// middleware for a matched response on this operation.
func (m *Method[S]) Use(middleware ...DeliveryMiddleware) {
	m.middleware = append(m.middleware, middleware...)
}

// ResponseFields allow-lists response JSON body paths that X-Mock-Fields may
// patch for every case on this operation.
func (m *Method[S]) ResponseFields(paths ...string) {
	m.responseFields = append(m.responseFields, paths...)
}

// Fake enables fake-data generation for every case on this operation that
// doesn't set its own policy.
func (m *Method[S]) Fake(policy ...FakePolicy) {
	m.fakerPolicies = append(m.fakerPolicies, policy...)
}

// CaseBuilder declares one ordered case: its match predicates and its
// reply. Every call on it returns itself so calls can chain.
type CaseBuilder[S any] struct {
	name           string
	isDefault      bool
	tags           []string
	responseFields []string
	fakerPolicies  []FakePolicy
	headers        http.Header
	delay          time.Duration

	predicates []func(*Request, *S) (bool, error)

	hasReply          bool
	hasReplyResponse  bool
	status            int
	value             any
	replyFunc         func(*S) (any, error)
	replyResponseFunc func(*S) (ResponseValue, error)
}

// When adds a predicate over the bound schema. All predicates on one case
// are ANDed and short-circuit in declaration order, interleaved with any
// WhenE/WhenRequest predicates in the order they were declared.
func (c *CaseBuilder[S]) When(predicate func(*S) bool) *CaseBuilder[S] {
	c.predicates = append(c.predicates, func(_ *Request, s *S) (bool, error) { return predicate(s), nil })
	return c
}

// WhenE adds an error-returning predicate. An error stops resolution for
// this request rather than merely advancing to the next case.
func (c *CaseBuilder[S]) WhenE(predicate func(*S) (bool, error)) *CaseBuilder[S] {
	c.predicates = append(c.predicates, func(_ *Request, s *S) (bool, error) { return predicate(s) })
	return c
}

// WhenRequest adds a predicate over the raw request snapshot alongside the
// bound schema. Use it for repeated query/header values, raw bytes, or
// other patterns the typed schema doesn't expose.
func (c *CaseBuilder[S]) WhenRequest(predicate func(*Request, *S) bool) *CaseBuilder[S] {
	c.predicates = append(c.predicates, func(r *Request, s *S) (bool, error) { return predicate(r, s), nil })
	return c
}

// Reply sets a static response value for this case.
func (c *CaseBuilder[S]) Reply(status int, response any) *CaseBuilder[S] {
	c.status = status
	c.value = response
	c.replyFunc = nil
	c.hasReply = true
	return c
}

// ReplyFunc builds the response value from the bound schema.
func (c *CaseBuilder[S]) ReplyFunc(status int, response func(*S) (any, error)) *CaseBuilder[S] {
	c.status = status
	c.replyFunc = response
	c.value = nil
	c.hasReply = true
	return c
}

// ReplyResponse builds the full response — status, value, headers, and
// delay — from the bound schema in one call. It is mutually exclusive with
// this case's Headers/Delay builder methods: use one or the other, not
// both, since ReplyResponse already owns every part of the response.
func (c *CaseBuilder[S]) ReplyResponse(response func(*S) (ResponseValue, error)) *CaseBuilder[S] {
	c.replyResponseFunc = response
	c.hasReplyResponse = true
	c.hasReply = true
	return c
}

// Delay adds a static, cancellation-aware delay before delivery.
func (c *CaseBuilder[S]) Delay(d time.Duration) *CaseBuilder[S] {
	c.delay = d
	return c
}

// Headers sets static response headers for this case.
func (c *CaseBuilder[S]) Headers(headers http.Header) *CaseBuilder[S] {
	c.headers = headers
	return c
}

// Tags attaches focus/documentation tags to this case.
func (c *CaseBuilder[S]) Tags(tags ...string) *CaseBuilder[S] {
	c.tags = append(c.tags, tags...)
	return c
}

// ResponseFields narrows the operation's response-field allow-list for this
// case specifically.
func (c *CaseBuilder[S]) ResponseFields(paths ...string) *CaseBuilder[S] {
	c.responseFields = append(c.responseFields, paths...)
	return c
}

// Fake overrides the operation-level fake policy for this case.
func (c *CaseBuilder[S]) Fake(policy ...FakePolicy) *CaseBuilder[S] {
	c.fakerPolicies = append(c.fakerPolicies, policy...)
	return c
}

// freeze validates every case and the operation as a whole, then builds the
// frozen, type-erased operationDefinition. schema is captured by value here
// (still typed as S) purely so its zero value can be recorded for
// inspection/OpenAPI identity; per-request binding is a later concern.
func (m *Method[S]) freeze(ctx methodContext, method string, schema S) (operationDefinition, error) {
	var errs []error

	if len(m.cases) == 0 {
		errs = append(errs, configErr(method, ctx.pattern, "", "operation has no cases"))
	}

	seenNames := map[string]bool{}
	defaultSeen := false
	cases := make([]caseDefinition, 0, len(m.cases))

	for i, c := range m.cases {
		if c.isDefault {
			if defaultSeen {
				errs = append(errs, configErr(method, ctx.pattern, c.name, "only one Default case is allowed"))
			}
			defaultSeen = true
		} else {
			if seenNames[c.name] {
				errs = append(errs, configErr(method, ctx.pattern, c.name, "duplicate case name"))
			}
			seenNames[c.name] = true
		}

		if !c.hasReply {
			errs = append(errs, configErr(method, ctx.pattern, c.name, "case has no Reply/ReplyFunc/ReplyResponse"))
		}

		if c.hasReplyResponse && (c.headers != nil || c.delay != 0) {
			errs = append(errs, configErr(method, ctx.pattern, c.name,
				"ReplyResponse already sets headers/delay; do not also call Headers/Delay on this case"))
		}
		if !c.hasReplyResponse && c.hasReply {
			if c.status < 100 || c.status > 599 {
				errs = append(errs, configErr(method, ctx.pattern, c.name, "status must be a valid HTTP status code (100-599)"))
			}
		}
		if c.delay < 0 {
			errs = append(errs, configErr(method, ctx.pattern, c.name, "delay must not be negative"))
		}
		if err := validateHeaderNames(c.headers); err != nil {
			errs = append(errs, configErr(method, ctx.pattern, c.name, err.Error()))
		}

		if err := validateFieldPaths(c.responseFields); err != nil {
			errs = append(errs, err)
		}
		if err := validateResponseFieldPolicyForType(responseValueType(c.value), fieldPolicyFromPaths(c.responseFields)); err != nil {
			errs = append(errs, configErr(method, ctx.pattern, c.name, err.Error()))
		}
		if len(c.responseFields) == 0 {
			if err := validateResponseFieldPolicyForType(responseValueType(c.value), fieldPolicyFromPaths(m.responseFields)); err != nil {
				errs = append(errs, configErr(method, ctx.pattern, c.name, err.Error()))
			}
		}
		if err := validateFakePoliciesForType(responseValueType(c.value), c.fakerPolicies); err != nil {
			errs = append(errs, configErr(method, ctx.pattern, c.name, err.Error()))
		}
		if len(c.fakerPolicies) == 0 {
			if err := validateFakePoliciesForType(responseValueType(c.value), m.fakerPolicies); err != nil {
				errs = append(errs, configErr(method, ctx.pattern, c.name, err.Error()))
			}
		}

		unconditional := c.isDefault || len(c.predicates) == 0
		if unconditional && i != len(m.cases)-1 {
			errs = append(errs, configErr(method, ctx.pattern, c.name, "an unconditional case must be the last case; later cases are unreachable"))
		}

		cases = append(cases, compileCase(c, unconditional))
	}

	if err := validateFieldPaths(m.responseFields); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return operationDefinition{}, errors.Join(errs...)
	}

	return operationDefinition{
		key:            operationKey{method: method, pattern: ctx.pattern},
		schema:         schema,
		info:           cloneOperation(m.info),
		cases:          cases,
		middleware:     append(cloneMiddleware(ctx.middleware), m.middleware...),
		responseFields: fieldPolicyFromPaths(cloneStrings(m.responseFields)),
		fakerPolicies:  append([]FakePolicy{}, m.fakerPolicies...),
	}, nil
}

func compileCase[S any](c *CaseBuilder[S], unconditional bool) caseDefinition {
	predicates := append([]func(*Request, *S) (bool, error){}, c.predicates...)
	status := c.status
	staticValue := c.value
	replyFunc := c.replyFunc
	replyResponseFunc := c.replyResponseFunc
	headers := c.headers
	delay := c.delay

	return caseDefinition{
		name:           c.name,
		tags:           cloneStrings(c.tags),
		isDefault:      c.isDefault,
		unconditional:  unconditional,
		responseFields: cloneStrings(c.responseFields),
		fakerPolicies:  append([]FakePolicy{}, c.fakerPolicies...),
		headers:        cloneHeader(c.headers),
		delay:          c.delay,
		evaluate: func(req *Request, bound any) (bool, error) {
			s, ok := bound.(*S)
			if !ok {
				return false, configErr("", "", c.name, "bound schema type mismatch")
			}
			for _, p := range predicates {
				ok, err := p(req, s)
				if err != nil {
					return false, err
				}
				if !ok {
					return false, nil
				}
			}
			return true, nil
		},
		respond: func(bound any) (ResponseValue, error) {
			s, ok := bound.(*S)
			if !ok {
				return ResponseValue{}, configErr("", "", c.name, "bound schema type mismatch")
			}
			if replyResponseFunc != nil {
				return replyResponseFunc(s)
			}
			value := staticValue
			if replyFunc != nil {
				v, err := replyFunc(s)
				if err != nil {
					return ResponseValue{}, err
				}
				value = v
			}
			return ResponseValue{Status: status, Value: value, Headers: cloneHeader(headers), Delay: delay}, nil
		},
	}
}

func validateHeaderNames(h http.Header) error {
	for name := range h {
		if strings.TrimSpace(name) == "" {
			return errors.New("header name must not be empty")
		}
	}
	return nil
}

func cloneOperation(o Operation) Operation {
	o.Tags = cloneStrings(o.Tags)
	return o
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}

func cloneHeader(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	return h.Clone()
}

func cloneMiddleware(m []DeliveryMiddleware) []DeliveryMiddleware {
	out := make([]DeliveryMiddleware, len(m))
	copy(out, m)
	return out
}

func responseValueType(v any) reflect.Type {
	if v == nil {
		return nil
	}
	if typed, ok := v.(fakeTypeCarrier); ok {
		return typed.fakeResultType()
	}
	return reflect.TypeOf(v)
}
