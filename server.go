package mock

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/michaelolof/gofi"
)

// Address is a bound server address, suitable for building client URLs.
type Address string

// Server is a compiled, running (or runnable) mock API. Build one with New.
type Server struct {
	fs               *gofi.FasthttpServer
	router           gofi.Router
	ops              []operationDefinition
	fallback         Fallback
	validationPolicy ValidationErrorPolicy
	faker            FakerConfig
	responseFields   ResponseFields
	middleware       []DeliveryMiddleware
	behaviors        *behaviorRuntime
	hooks            *hooksRuntime
	docs             Docs
	focus            []string
	focusExcludedOps int
	production       bool

	mu       sync.Mutex
	addr     Address
	listener net.Listener
	started  bool
	closed   bool
	serveErr error
}

// New validates and freezes routes into a Server. The returned Server owns
// its own standalone gofi router, fully registered and ready for Listen or
// Start; New never binds a socket itself.
func New(config Config, routes ...Routes) (*Server, error) {
	var err error
	var errs []error
	config.ResponseFields, err = normalizeResponseFieldsConfig(config.ResponseFields)
	if err != nil {
		errs = append(errs, err)
	}
	if config.Production && config.ResponseFields.Enabled {
		errs = append(errs, configFieldErr("responseFields", "Config.ResponseFields must be disabled in production mode"))
	}
	config.BehaviorHeader, err = normalizeBehaviorHeader(config.BehaviorHeader)
	if err != nil {
		errs = append(errs, err)
	}
	config.BehaviorSessionHeader, err = normalizeBehaviorSessionHeader(config.BehaviorSessionHeader)
	if err != nil {
		errs = append(errs, err)
	}
	if config.Production && len(config.Behaviors) > 0 {
		errs = append(errs, configFieldErr("behaviors", "Config.Behaviors must be disabled in production mode"))
	}
	hooks := newHooksRuntime(config.Hooks)

	r := newRegistry()
	r.add(routes...)
	ops, report, err := r.freeze(freezeOptions{
		basePath:   config.BasePath,
		focus:      config.Focus,
		production: config.Production,
	})
	if err != nil {
		errs = append(errs, err)
	}
	if report.focusApplied {
		hooks.warn(fmt.Sprintf("mock focus active: selectors=%v excluded_operations=%d", report.focus, report.excludedOps))
	}

	fallback := config.Fallback
	if fallback == nil {
		fallback = defaultFallback()
	}
	if err := registerFakeProviders(config.Faker.Providers); err != nil {
		errs = append(errs, err)
	}
	behaviors, err := newBehaviorRuntime(config.Behaviors, config.BehaviorHeader, config.BehaviorSessionHeader)
	if err != nil {
		errs = append(errs, err)
	}
	if behaviors != nil {
		behaviors.onEvent = hooks.decide
	}

	fs := gofi.NewFasthttpServer()
	router := fs.Router()

	disabled := false
	router.Configure(gofi.Config{MethodNotAllowed: &disabled})
	router.Use(notFoundMiddleware(fallback, hooks))

	rt := &serverRuntime{
		fallback:         fallback,
		validationPolicy: config.ValidationErrors,
		faker:            config.Faker,
		responseFields:   config.ResponseFields,
		middleware:       cloneMiddleware(config.Middleware),
		behavior:         behaviors,
		hooks:            hooks,
	}
	for i := range ops {
		if err := registerOperation(router, &ops[i], rt); err != nil {
			errs = append(errs, err)
		}
	}

	if config.Docs.Enabled {
		if err := registerDocs(router, config.Docs, ops); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &Server{
		fs:               fs,
		router:           router,
		ops:              ops,
		fallback:         fallback,
		validationPolicy: config.ValidationErrors,
		faker:            config.Faker,
		responseFields:   config.ResponseFields,
		middleware:       cloneMiddleware(config.Middleware),
		behaviors:        behaviors,
		hooks:            hooks,
		docs:             config.Docs,
		focus:            cloneStrings(report.focus),
		focusExcludedOps: report.excludedOps,
		production:       config.Production,
		addr:             Address(config.Address),
	}, nil
}

// Listen binds Config.Address (or its default) and blocks until the server
// stops or fails.
func (s *Server) Listen() error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("mock: server already started")
	}
	s.started = true
	addr := listenAddr(string(s.addr))
	s.mu.Unlock()

	return s.fs.Listen(addr)
}

// Start binds an address (ephemeral if Config.Address requests port 0 or is
// empty), serves it in the background, and returns the actual bound
// address. Use it in tests; use Listen for a long-running process.
func (s *Server) Start() (Address, error) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return "", errors.New("mock: server already started")
	}
	if s.closed {
		s.mu.Unlock()
		return "", errors.New("mock: server already closed")
	}

	ln, err := net.Listen("tcp", listenAddr(string(s.addr)))
	if err != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("mock: listen: %w", err)
	}

	s.listener = ln
	s.addr = Address(ln.Addr().String())
	s.started = true
	addr := s.addr
	s.mu.Unlock()

	go func() {
		err := s.fs.ListenOnListener(ln)
		s.mu.Lock()
		// Shutdown/Close closing the listener produces an expected error
		// here; only record it if we didn't ask for that.
		if !s.closed && err != nil {
			s.serveErr = err
		}
		s.mu.Unlock()
	}()

	return addr, nil
}

// Close idempotently shuts the server down, waiting for in-flight requests
// or ctx's deadline, whichever comes first. Calling Close before Start/
// Listen, or more than once, is safe and a no-op after the first call.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	started := s.started
	s.mu.Unlock()

	if !started {
		return nil
	}
	return s.fs.ShutdownWithContext(ctx)
}

// ServeError returns the most recent unexpected error from a background
// Start goroutine, if any. It is nil during normal operation and after a
// clean Close.
func (s *Server) ServeError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serveErr
}

// MountOption configures an advanced Mount call.
type MountOption func(*mountOptions)

type mountOptions struct {
	globalFallback bool
}

// WithGlobalFallback makes Mount also install the mock fallback as global
// 404/405 handling on the host router. Without it (the default), only
// registered-route case misses reach the mock fallback; the host keeps
// owning every unrelated 404/405.
func WithGlobalFallback() MountOption {
	return func(o *mountOptions) { o.globalFallback = true }
}

// Mount registers this Server's compiled operations onto an existing,
// caller-owned gofi.Router — the advanced path for embedding mocks inside a
// larger application. Mount never closes router; that remains the caller's
// responsibility entirely.
func (s *Server) Mount(router gofi.Router, options ...MountOption) error {
	var opts mountOptions
	for _, o := range options {
		o(&opts)
	}

	if opts.globalFallback {
		router.Use(notFoundMiddleware(s.fallback, s.hooks))
	}

	rt := &serverRuntime{
		fallback:         s.fallback,
		validationPolicy: s.validationPolicy,
		faker:            s.faker,
		responseFields:   s.responseFields,
		middleware:       cloneMiddleware(s.middleware),
		behavior:         s.behaviors,
		hooks:            s.hooks,
	}
	var errs []error
	for i := range s.ops {
		if err := registerOperation(router, &s.ops[i], rt); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// OpenAPISpec returns the OpenAPI document for this server's compiled
// operations, independent of whether Docs.Enabled is set.
func (s *Server) OpenAPISpec(opts ...gofi.DocsOptions) gofi.Docs {
	var o gofi.DocsOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return gofi.OpenAPISpec(s.router, o)
}

// Test dispatches an in-memory request through this server's full standalone
// pipeline and records the response, without binding a socket. It runs exactly
// what a live request would: gofi schema binding/validation, ordered case
// matching, fallback on miss (including method-miss, since standalone mode
// disables gofi's 405), faker, response-field patching, delivery middleware,
// and built-in behaviors.
//
// It mirrors gofi's Router.Test signature so callers can reuse the familiar
// gofi.TestOptions / gofi.InjectResponse shapes:
//
//	resp, err := server.Test(gofi.TestOptions{Method: "GET", Path: "/users/42"})
//	// resp.StatusCode, resp.HeaderMap, resp.Body
//
// Test is independent of Listen/Start/Close: it works before the server is
// started and after it is closed, since it dispatches through the route tree
// directly rather than through the network server.
func (s *Server) Test(opts gofi.TestOptions) (*gofi.InjectResponse, error) {
	return s.router.Test(opts)
}

// ResetBehaviorState clears in-memory built-in behavior state, currently
// the retry counters.
func (s *Server) ResetBehaviorState() {
	if s == nil || s.behaviors == nil {
		return
	}
	s.behaviors.retry.reset()
}

func listenAddr(addr string) string {
	if addr == "" {
		return ":0"
	}
	if !strings.Contains(addr, ":") {
		return ":" + addr
	}
	return addr
}
