package mock

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
)

type deliveryOK struct {
	Body struct {
		Name string `json:"name" validate:"required"`
	}
}

type deliverySchema struct {
	Ok deliveryOK
}

func deliveryBase(name string) deliveryOK {
	var ok deliveryOK
	ok.Body.Name = name
	return ok
}

func TestDelivery_ExactOrder_GlobalOuterInnerOperationFinal(t *testing.T) {
	var order []string
	record := func(name string) DeliveryMiddleware {
		return func(c *DeliveryContext, next DeliveryNext) error {
			order = append(order, name)
			return next(c)
		}
	}

	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{record("global")},
	}, WithMiddleware(record("outer"), Group("/x",
		WithMiddleware(record("inner"), Route("",
			GET(deliverySchema{}, func(m *Method[deliverySchema]) {
				m.Use(record("operation"))
				m.Default().Reply(http.StatusOK, deliveryBase("base"))
			}),
		)),
	)))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
	}
	got := strings.Join(order, ",")
	if got != "global,outer,inner,operation" {
		t.Fatalf("unexpected middleware order: %s", got)
	}
}

func TestDelivery_ObserveMutateReplaceAndFieldsContext(t *testing.T) {
	var sawField string
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			if c.Fields != nil {
				if v, ok := c.Fields["name"].(string); ok {
					sawField = v
				}
			}
			c.Response.Headers.Set("X-Observed", "1")
			c.Response.Value = deliveryBase("mutated")
			return next(c)
		}},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.ResponseFields("name")
		m.Default().Reply(http.StatusOK, deliveryBase("base"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/x",
		Headers: map[string]string{"X-Mock-Fields": `{"name":"Grace"}`},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sawField != "Grace" {
		t.Fatalf("want decoded fields on context, got %q", sawField)
	}
	if resp.Header("X-Observed") != "1" || !strings.Contains(string(resp.Body), `"name":"mutated"`) {
		t.Fatalf("want mutated response and header, got headers=%v body=%s", resp.HeaderMap, resp.Body)
	}
}

func TestDelivery_WaitAndFinalValidation(t *testing.T) {
	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			if err := c.Wait(20 * time.Millisecond); err != nil {
				return err
			}
			c.Response.Value = struct {
				Body struct {
					Name int `json:"name"`
				}
			}{}
			return next(c)
		}},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("base"))
	})))

	start := time.Now()
	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 15*time.Millisecond {
		t.Fatalf("want wait applied, took %v", elapsed)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("want gofi validation failure after mutation, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestDelivery_SendRawBypassesValidation(t *testing.T) {
	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			return c.SendRaw(http.StatusTeapot, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{"broken":true}`))
		}},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("base"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusTeapot || string(resp.Body) != `{"broken":true}` {
		t.Fatalf("want raw response, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestDelivery_MissingNextDoubleNextAndTerminalAfterDelivery(t *testing.T) {
	t.Run("missing-next", func(t *testing.T) {
		s := newTestServer(t, Config{
			Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
				return nil
			}},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("base"))
		})))

		resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("want 500, got %d: %s", resp.StatusCode, resp.Body)
		}
	})

	t.Run("double-next", func(t *testing.T) {
		s := newTestServer(t, Config{
			Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
				if err := next(c); err != nil {
					return err
				}
				return next(c)
			}},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("base"))
		})))

		resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("want 500, got %d: %s", resp.StatusCode, resp.Body)
		}
	})

	t.Run("terminal-after-delivery", func(t *testing.T) {
		s := newTestServer(t, Config{
			Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
				if err := next(c); err != nil {
					return err
				}
				return c.SendRaw(http.StatusOK, nil, []byte("late"))
			}},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("base"))
		})))

		resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("want 500, got %d: %s", resp.StatusCode, resp.Body)
		}
	})
}

func TestDelivery_HeaderBehaviorClaimCollisionUnknownAndMalformed(t *testing.T) {
	var calls []string
	claimA := HeaderBehavior("alpha", func(c *DeliveryContext, next DeliveryNext) error {
		calls = append(calls, "alpha-1")
		return next(c)
	})
	claimB := HeaderBehavior("alpha", func(c *DeliveryContext, next DeliveryNext) error {
		calls = append(calls, "alpha-2")
		return next(c)
	})
	claimC := HeaderBehavior("beta", func(c *DeliveryContext, next DeliveryNext) error {
		calls = append(calls, "beta")
		return next(c)
	})

	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{claimA, claimB, claimC},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("base"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/x",
		Headers: map[string]string{"X-Mock-Behavior": "alpha=1,broken=,beta"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
	}
	got := strings.Join(calls, ",")
	if got != "alpha-1,beta" {
		t.Fatalf("unexpected behavior claims: %s", got)
	}

	calls = nil
	resp, err = s.router.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/x",
		Headers: map[string]string{"X-Mock-Behavior": "=,gamma"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(calls) != 0 || resp.StatusCode != http.StatusOK {
		t.Fatalf("malformed/unknown directives should fail open, calls=%v status=%d", calls, resp.StatusCode)
	}
}

func TestDelivery_MiddlewareDoesNotRunOnFallback(t *testing.T) {
	var middlewareRan bool
	var fallbackRan bool
	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			middlewareRan = true
			return next(c)
		}},
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			fallbackRan = true
			return c.SendString(http.StatusBadGateway, "fallback")
		}),
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Case("never").When(func(*deliverySchema) bool { return false }).Reply(http.StatusOK, deliveryBase("base"))
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fallbackRan || middlewareRan {
		t.Fatalf("want fallback only, middleware=%v fallback=%v", middlewareRan, fallbackRan)
	}
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestDelivery_WaitCancellationAndTerminalHooks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dctx := &DeliveryContext{Request: &Request{Context: ctx}}
	if err := dctx.Wait(time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context cancellation, got %v", err)
	}

	var rawCalled, closeCalled, hangCalled bool
	control := &deliveryControl{
		sendRawHook: func(status int, headers http.Header, body []byte) error {
			rawCalled = status == http.StatusAccepted && string(body) == "raw" && headers.Get("X-Test") == "1"
			return nil
		},
		closeConnectionHook: func() error {
			closeCalled = true
			return nil
		},
		hangHook: func() error {
			hangCalled = true
			return nil
		},
	}
	dctx = &DeliveryContext{control: control}
	if err := dctx.SendRaw(http.StatusAccepted, http.Header{"X-Test": []string{"1"}}, []byte("raw")); err != nil {
		t.Fatalf("unexpected raw error: %v", err)
	}
	if !rawCalled {
		t.Fatal("raw hook not called")
	}

	control = &deliveryControl{closeConnectionHook: func() error { closeCalled = true; return nil }}
	dctx = &DeliveryContext{control: control}
	if err := dctx.CloseConnection(); err != nil {
		t.Fatalf("unexpected close error: %v", err)
	}
	if !closeCalled {
		t.Fatal("close hook not called")
	}

	control = &deliveryControl{hangHook: func() error { hangCalled = true; return nil }}
	dctx = &DeliveryContext{control: control}
	if err := dctx.Hang(); err != nil {
		t.Fatalf("unexpected hang error: %v", err)
	}
	if !hangCalled {
		t.Fatal("hang hook not called")
	}
}

func TestDelivery_ConcurrentStatelessMiddlewareIsRaceSafe(t *testing.T) {
	s := newTestServer(t, Config{
		Middleware: []DeliveryMiddleware{func(c *DeliveryContext, next DeliveryNext) error {
			c.Response.Headers.Set("X-Test", "1")
			return next(c)
		}},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("base"))
	})))

	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if resp.StatusCode != http.StatusOK || resp.Header("X-Test") != "1" {
				t.Errorf("unexpected response %d headers=%v body=%s", resp.StatusCode, resp.HeaderMap, resp.Body)
			}
		}()
	}
	wg.Wait()
}
