package mock

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
)

type compatibilityBody struct {
	Code string `json:"code"`
}

type compatReply struct {
	Body compatibilityBody
}

type compatibilitySchema struct {
	Request struct {
		Path struct {
			ID string `json:"id"`
		}
		Query struct {
			Mode string `json:"mode"`
		}
		Header struct {
			Plan string `json:"x-plan"`
		}
	}
	Ok              compatReply
	Created         compatReply
	PaymentRequired compatReply
}

func TestCompatibility_ObservableFixtures(t *testing.T) {
	var lastErr *RuntimeError
	s := newTestServer(t, Config{
		BehaviorSessionHeader: "X-Session",
		Behaviors: map[string]Behaviors{
			"/payments": {
				Retry: &RetryBehavior{Count: 2},
				Delay: &DelayBehavior{Default: 40 * time.Millisecond, Max: 80 * time.Millisecond},
			},
			"/payments/admin": {
				Delay: &DelayBehavior{Default: 5 * time.Millisecond, Max: 10 * time.Millisecond},
			},
		},
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			return c.SendString(http.StatusBadGateway, "upstream")
		}),
		Hooks: Hooks{
			Error: func(err *RuntimeError) { lastErr = err },
		},
	}, Group("",
		Route("/payments/:id", POST(compatibilitySchema{}, func(m *Method[compatibilitySchema]) {
			m.Case("declined").When(func(s *compatibilitySchema) bool {
				return s.Request.Query.Mode == "declined"
			}).Headers(http.Header{"X-Mock": []string{"1"}}).Reply(http.StatusPaymentRequired, compatReply{Body: compatibilityBody{Code: "card_declined"}})
			m.Case("dynamic").When(func(s *compatibilitySchema) bool {
				return s.Request.Header.Plan == "enterprise"
			}).Delay(20*time.Millisecond).ReplyFunc(http.StatusCreated, func(s *compatibilitySchema) (any, error) {
				return compatReply{Body: compatibilityBody{Code: "approved-" + s.Request.Path.ID}}, nil
			})
		})),
		Route("/payments/admin", GET(compatibilitySchema{}, func(m *Method[compatibilitySchema]) {
			m.Default().Reply(http.StatusOK, compatReply{Body: compatibilityBody{Code: "admin"}})
		})),
	))

	t.Run("ordered-match-static-status-headers-and-body", func(t *testing.T) {
		resp, err := s.router.Test(gofi.TestOptions{
			Method:  http.MethodPost,
			Path:    "/payments/123?mode=declined",
			Headers: map[string]string{"X-Plan": "starter"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusPaymentRequired || resp.Header("X-Mock") != "1" || !strings.Contains(string(resp.Body), `"code":"card_declined"`) {
			t.Fatalf("unexpected declined fixture response: %d headers=%v body=%s runtime=%v", resp.StatusCode, resp.HeaderMap, resp.Body, lastErr)
		}
	})

	t.Run("partial-matcher-and-server-fallback-behavior", func(t *testing.T) {
		resp, err := s.router.Test(gofi.TestOptions{
			Method:  http.MethodPost,
			Path:    "/payments/123",
			Headers: map[string]string{"X-Plan": "starter"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusBadGateway || string(resp.Body) != "upstream" {
			t.Fatalf("want fallback observable behavior, got %d: %s", resp.StatusCode, resp.Body)
		}
	})

	t.Run("dynamic-status-body-and-delay", func(t *testing.T) {
		start := time.Now()
		resp, err := s.router.Test(gofi.TestOptions{
			Method:  http.MethodPost,
			Path:    "/payments/abc",
			Headers: map[string]string{"X-Plan": "enterprise"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusCreated || !strings.Contains(string(resp.Body), `"code":"approved-abc"`) {
			t.Fatalf("unexpected dynamic fixture response: %d %s runtime=%v", resp.StatusCode, resp.Body, lastErr)
		}
		if elapsed := time.Since(start); elapsed < 15*time.Millisecond {
			t.Fatalf("want dynamic fixture delay, got %v", elapsed)
		}
	})

	t.Run("retry-cycle-observable", func(t *testing.T) {
		for i, want := range []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusCreated} {
			resp, err := s.router.Test(gofi.TestOptions{
				Method:  http.MethodPost,
				Path:    "/payments/retryable",
				Headers: map[string]string{defaultBehaviorHeader: "retry", "X-Plan": "enterprise", "X-Session": "compat"},
			})
			if err != nil {
				t.Fatalf("attempt %d unexpected error: %v", i+1, err)
			}
			if resp.StatusCode != want {
				t.Fatalf("attempt %d: want %d, got %d: %s runtime=%v", i+1, want, resp.StatusCode, resp.Body, lastErr)
			}
		}
	})

	t.Run("longest-prefix-delay-wins", func(t *testing.T) {
		start := time.Now()
		resp, err := s.router.Test(gofi.TestOptions{
			Method:  http.MethodGet,
			Path:    "/payments/admin",
			Headers: map[string]string{defaultBehaviorHeader: "delay"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got %d: %s runtime=%v", resp.StatusCode, resp.Body, lastErr)
		}
		if elapsed := time.Since(start); elapsed > 30*time.Millisecond {
			t.Fatalf("want longest-prefix short delay, got %v", elapsed)
		}
	})
}
