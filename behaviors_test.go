package mock

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
)

type fixedRandom struct {
	mu     sync.Mutex
	values []float64
	index  int
}

func (r *fixedRandom) Float64() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.values) == 0 {
		return 0
	}
	v := r.values[r.index%len(r.values)]
	r.index++
	return v
}

func TestBehaviors_PrefixNormalizationAndMatching(t *testing.T) {
	rt, err := newBehaviorRuntime(map[string]Behaviors{
		"/users":       {Retry: &RetryBehavior{Count: 1}},
		"/users/admin": {Delay: &DelayBehavior{Default: 10 * time.Millisecond}},
		"/":            {Reset: &ResetBehavior{}},
	}, defaultBehaviorHeader, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tests := []struct {
		path      string
		wantDelay bool
		wantRetry bool
		wantReset bool
	}{
		{path: "/users", wantRetry: true},
		{path: "/users/123", wantRetry: true},
		{path: "/users/admin", wantDelay: true},
		{path: "/users/admin/42", wantDelay: true},
		{path: "/userss", wantReset: true},
		{path: "/anywhere", wantReset: true},
	}
	for _, tc := range tests {
		got, ok := rt.match(tc.path)
		if !ok {
			t.Fatalf("%s: expected a match", tc.path)
		}
		if (got.delay != nil) != tc.wantDelay || (got.retry != nil) != tc.wantRetry || (got.reset != nil) != tc.wantReset {
			t.Fatalf("%s: got delay=%v retry=%v reset=%v", tc.path, got.delay != nil, got.retry != nil, got.reset != nil)
		}
	}
}

func TestBehaviors_HeaderParsingDefaultsInvalidAndCustomHeader(t *testing.T) {
	s := newTestServer(t, Config{
		BehaviorHeader: "X-Test-Behavior",
		Behaviors: map[string]Behaviors{
			"/x": {
				Delay: &DelayBehavior{Default: 20 * time.Millisecond, Max: 50 * time.Millisecond},
				Retry: &RetryBehavior{Count: 1},
			},
		},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Delay(time.Second).Reply(http.StatusOK, deliveryBase("base"))
	})))

	t.Run("delay-clamped-and-custom-header", func(t *testing.T) {
		start := time.Now()
		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{"X-Test-Behavior": "delay=200"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
		}
		if elapsed := time.Since(start); elapsed < 40*time.Millisecond || elapsed > 200*time.Millisecond {
			t.Fatalf("want clamped delay around 50ms, got %v", elapsed)
		}
	})

	t.Run("invalid-known-directive-fails-open", func(t *testing.T) {
		start := time.Now()
		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{"X-Test-Behavior": "delay=-10"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
		}
		if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
			t.Fatalf("want original 1s delay preserved, got %v", elapsed)
		}
	})

	t.Run("retry-default-count", func(t *testing.T) {
		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{"X-Test-Behavior": "retry"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("want retry failure, got %d: %s", resp.StatusCode, resp.Body)
		}
	})

	t.Run("unknown-directive-fails-open", func(t *testing.T) {
		start := time.Now()
		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{"X-Test-Behavior": "unknown"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got %d: %s", resp.StatusCode, resp.Body)
		}
		if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
			t.Fatalf("want original 1s delay preserved, got %v", elapsed)
		}
	})
}

func TestBehaviors_FlakyAndRetrySyntheticFailurePrecedence(t *testing.T) {
	s := newTestServer(t, Config{
		Behaviors: map[string]Behaviors{
			"/flaky": {
				Failure: &SyntheticFailure{
					Status:  http.StatusBadGateway,
					Headers: http.Header{"X-Prefix": []string{"1"}},
					Value:   "prefix failure",
				},
				Flaky: &FlakyBehavior{
					Rate:   1,
					Random: &fixedRandom{values: []float64{0}},
					Failure: &SyntheticFailure{
						Status:  http.StatusTeapot,
						Headers: http.Header{"X-Flaky": []string{"1"}},
						Value:   "flaky failure",
					},
				},
			},
			"/retry": {
				Failure: &SyntheticFailure{
					Status:  http.StatusBadGateway,
					Headers: http.Header{"X-Prefix": []string{"1"}},
					Value:   "prefix failure",
				},
				Retry: &RetryBehavior{Count: 1},
			},
		},
	}, Group("",
		Route("/flaky", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})),
		Route("/retry", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})),
	))

	resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/flaky", map[string]string{defaultBehaviorHeader: "flaky"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusTeapot || string(resp.Body) != "flaky failure" || resp.Header("X-Flaky") != "1" {
		t.Fatalf("want behavior-specific flaky failure, got status=%d headers=%v body=%s", resp.StatusCode, resp.HeaderMap, resp.Body)
	}

	resp, err = s.router.Test(gofiTestOptions(http.MethodGet, "/retry", map[string]string{defaultBehaviorHeader: "retry"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusBadGateway || string(resp.Body) != "prefix failure" || resp.Header("X-Prefix") != "1" {
		t.Fatalf("want prefix-level retry failure, got status=%d headers=%v body=%s", resp.StatusCode, resp.HeaderMap, resp.Body)
	}
}

func TestBehaviors_RetrySessionCycleAndManualReset(t *testing.T) {
	s := newTestServer(t, Config{
		BehaviorSessionHeader: "X-Session",
		Behaviors: map[string]Behaviors{
			"/x": {Retry: &RetryBehavior{Count: 2}},
		},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("ok"))
	})))

	call := func(session string, want int) {
		t.Helper()
		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{
			defaultBehaviorHeader: "retry",
			"X-Session":           session,
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != want {
			t.Fatalf("session %q: want %d, got %d: %s", session, want, resp.StatusCode, resp.Body)
		}
	}

	call("a", http.StatusServiceUnavailable)
	call("a", http.StatusServiceUnavailable)
	call("a", http.StatusOK)
	call("a", http.StatusServiceUnavailable)

	call("b", http.StatusServiceUnavailable)
	call("b", http.StatusServiceUnavailable)
	call("b", http.StatusOK)

	s.ResetBehaviorState()
	call("a", http.StatusServiceUnavailable)
}

func TestBehaviors_NoEffectOnFallbackAndProductionRejected(t *testing.T) {
	t.Run("fallback-ignores-header", func(t *testing.T) {
		var fallbackRan bool
		s := newTestServer(t, Config{
			Behaviors: map[string]Behaviors{
				"/x": {Retry: &RetryBehavior{Count: 1}},
			},
			Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
				fallbackRan = true
				return c.SendString(http.StatusBadGateway, "fallback")
			}),
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Case("never").When(func(*deliverySchema) bool { return false }).Reply(http.StatusOK, deliveryBase("ok"))
		})))

		resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{defaultBehaviorHeader: "retry"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !fallbackRan || resp.StatusCode != http.StatusBadGateway || string(resp.Body) != "fallback" {
			t.Fatalf("want fallback untouched, got fallback=%v status=%d body=%s", fallbackRan, resp.StatusCode, resp.Body)
		}
	})

	t.Run("production-rejects-behaviors", func(t *testing.T) {
		_, err := New(Config{
			Production: true,
			Behaviors: map[string]Behaviors{
				"/": {Reset: &ResetBehavior{}},
			},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})))
		if err == nil || !strings.Contains(err.Error(), "Config.Behaviors must be disabled") {
			t.Fatalf("want production rejection, got %v", err)
		}
	})
}

func TestBehaviors_TimeoutHangCloseAndReset_WithRealSockets(t *testing.T) {
	t.Run("timeout-hang", func(t *testing.T) {
		s := newTestServer(t, Config{
			Behaviors: map[string]Behaviors{
				"/x": {Timeout: &TimeoutBehavior{Mode: TimeoutHang}},
			},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})))
		addr := startServerOrSkip(t, s)
		defer func() { _ = s.Close(context.Background()) }()

		client := &http.Client{Timeout: 100 * time.Millisecond}
		req, _ := http.NewRequest(http.MethodGet, "http://"+string(addr)+"/x", nil)
		req.Header.Set(defaultBehaviorHeader, "timeout")
		_, err := client.Do(req)
		if err == nil || !strings.Contains(err.Error(), "Client.Timeout") {
			t.Fatalf("want client timeout, got %v", err)
		}
	})

	t.Run("timeout-close", func(t *testing.T) {
		s := newTestServer(t, Config{
			Behaviors: map[string]Behaviors{
				"/x": {Timeout: &TimeoutBehavior{Mode: TimeoutClose, After: 40 * time.Millisecond}},
			},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})))
		addr := startServerOrSkip(t, s)
		defer func() { _ = s.Close(context.Background()) }()

		body, err, elapsed := rawExchange(t, string(addr), "GET /x HTTP/1.1\r\nHost: test\r\nX-Mock-Behavior: timeout\r\nConnection: close\r\n\r\n", 300*time.Millisecond)
		if len(body) != 0 {
			t.Fatalf("want no HTTP response bytes, got %q (err=%v)", body, err)
		}
		if elapsed < 30*time.Millisecond {
			t.Fatalf("want delayed close, got %v", elapsed)
		}
	})

	t.Run("reset", func(t *testing.T) {
		s := newTestServer(t, Config{
			Behaviors: map[string]Behaviors{
				"/x": {Reset: &ResetBehavior{}},
			},
		}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
			m.Default().Reply(http.StatusOK, deliveryBase("ok"))
		})))
		addr := startServerOrSkip(t, s)
		defer func() { _ = s.Close(context.Background()) }()

		body, err, elapsed := rawExchange(t, string(addr), "GET /x HTTP/1.1\r\nHost: test\r\nX-Mock-Behavior: reset\r\nConnection: close\r\n\r\n", 300*time.Millisecond)
		if len(body) != 0 {
			t.Fatalf("want no HTTP response bytes, got %q (err=%v)", body, err)
		}
		if elapsed > 150*time.Millisecond {
			t.Fatalf("want prompt reset, got %v", elapsed)
		}
	})
}

func TestBehaviors_ConcurrentRetryIsRaceSafe(t *testing.T) {
	s := newTestServer(t, Config{
		BehaviorSessionHeader: "X-Session",
		Behaviors: map[string]Behaviors{
			"/x": {Retry: &RetryBehavior{Count: 1}},
		},
	}, Route("/x", GET(deliverySchema{}, func(m *Method[deliverySchema]) {
		m.Default().Reply(http.StatusOK, deliveryBase("ok"))
	})))

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, err := s.router.Test(gofiTestOptions(http.MethodGet, "/x", map[string]string{
				defaultBehaviorHeader: "retry",
				"X-Session":           strconvSession(i),
			}))
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("want first retry failure, got %d: %s", resp.StatusCode, resp.Body)
			}
		}(i)
	}
	wg.Wait()
}

func rawExchange(t *testing.T, addr string, request string, timeout time.Duration) ([]byte, error, time.Duration) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	defer conn.Close()

	start := time.Now()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("WriteString: %v", err)
	}
	body, readErr := io.ReadAll(conn)
	return body, readErr, time.Since(start)
}

func startServerOrSkip(t *testing.T, s *Server) Address {
	t.Helper()
	addr, err := s.Start()
	if err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skipf("local TCP bind unavailable in this sandbox: %v", err)
		}
		t.Fatalf("Start: %v", err)
	}
	return addr
}

func gofiTestOptions(method string, path string, headers map[string]string) gofi.TestOptions {
	return gofi.TestOptions{Method: method, Path: path, Headers: headers}
}

func strconvSession(i int) string {
	return fmt.Sprintf("session-%d", i)
}
