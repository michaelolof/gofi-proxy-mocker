package mock

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
)

func TestServer_StartListenAndCloseLifecycle(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("live"))))

	addr, err := s.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if addr == "" {
		t.Fatal("Start must report a non-empty ephemeral address")
	}

	resp, err := http.Get("http://" + string(addr) + "/x")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", resp.StatusCode, body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Close is idempotent.
	if err := s.Close(ctx); err != nil {
		t.Fatalf("second Close must be a no-op, got: %v", err)
	}

	if err := s.ServeError(); err != nil {
		t.Fatalf("want no unexpected serve error after a clean close, got: %v", err)
	}
}

func TestServer_DoubleStartIsRejected(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))
	defer func() { _ = s.Close(context.Background()) }()

	if _, err := s.Start(); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	if _, err := s.Start(); err == nil {
		t.Fatal("want an error starting an already-started server")
	}
}

func TestServer_StartAfterCloseIsRejected(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close before Start must be a safe no-op, got: %v", err)
	}
	if _, err := s.Start(); err == nil {
		t.Fatal("want an error starting a closed server")
	}
}

func TestServer_CloseBeforeStartIsSafe(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("want Close before Start to be a no-op, got: %v", err)
	}
}

func TestServer_TwoInstancesGetIndependentEphemeralAddresses(t *testing.T) {
	s1 := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("one"))))
	s2 := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("two"))))
	defer func() { _ = s1.Close(context.Background()) }()
	defer func() { _ = s2.Close(context.Background()) }()

	addr1, err := s1.Start()
	if err != nil {
		t.Fatalf("Start s1: %v", err)
	}
	addr2, err := s2.Start()
	if err != nil {
		t.Fatalf("Start s2: %v", err)
	}
	if addr1 == addr2 {
		t.Fatalf("want distinct ephemeral addresses, both got %s", addr1)
	}
}

func TestServer_MountRegisteredMissVersusUnrelatedHost404(t *testing.T) {
	s := newTestServer(t, Config{
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			return c.SendString(http.StatusNotFound, "mock fallback")
		}),
	}, Route("/mock-only", GET(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
		m.Case("never").When(func(s *gofiTestSchema) bool { return false }).Reply(http.StatusOK, gofiTestOK{})
	})))

	host := gofi.NewRouter()
	host.Get("/host-only", gofi.RouteOptions{Handler: func(c gofi.Context) error {
		return c.SendString(http.StatusOK, "host route")
	}})
	if err := s.Mount(host); err != nil {
		t.Fatalf("Mount: %v", err)
	}

	// Registered mock route, case miss -> mock fallback.
	resp, err := host.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/mock-only"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound || string(resp.Body) != "mock fallback" {
		t.Fatalf("want the mock fallback for a registered-route case miss, got status=%d body=%s", resp.StatusCode, resp.Body)
	}

	// Unrelated host 404 stays the host's own, untouched by default.
	resp, err = host.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/nothing-here"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound || string(resp.Body) == "mock fallback" {
		t.Fatalf("want the host's own 404 preserved, got status=%d body=%s", resp.StatusCode, resp.Body)
	}

	// Host's own route still works.
	resp, err = host.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/host-only"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(resp.Body) != "host route" {
		t.Fatalf("host route broken after mount: %s", resp.Body)
	}
}

func TestServer_MountWithGlobalFallbackTakesOverHost404(t *testing.T) {
	s := newTestServer(t, Config{
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			return c.SendString(http.StatusNotFound, "mock fallback took over")
		}),
	}, Route("/mock-only", GET(gofiTestSchema{}, replyFrom("ok"))))

	host := gofi.NewRouter()
	if err := s.Mount(host, WithGlobalFallback()); err != nil {
		t.Fatalf("Mount: %v", err)
	}

	resp, err := host.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/nothing-here"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(resp.Body) != "mock fallback took over" {
		t.Fatalf("want opt-in global fallback to own unrelated 404s, got: %s", resp.Body)
	}
}

func TestServer_MountDoesNotCloseHostRouter(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/mock-only", GET(gofiTestSchema{}, replyFrom("ok"))))
	host := gofi.NewRouter()
	if err := s.Mount(host); err != nil {
		t.Fatalf("Mount: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// The host router (never started/stopped by us) must still serve.
	resp, err := host.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/mock-only"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host router should be unaffected by the mock Server's Close, got %d", resp.StatusCode)
	}
}
