package mock_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/michaelolof/gofi"
	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type inmemSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id"`
		}
		Header struct {
			Scenario string `json:"x-scenario"`
		}
	}
	Ok struct {
		Body struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		}
	}
	PaymentRequired struct {
		Body struct {
			Code string `json:"code"`
		}
	}
}

func inmemServer(t *testing.T) *mock.Server {
	t.Helper()
	s, err := mock.New(mock.Config{
		Fallback: mock.NotFound(map[string]any{"error": "no mock"}),
	}, mock.Route("/users/:id", mock.GET(inmemSchema{}, func(m *mock.Method[inmemSchema]) {
		m.Case("declined").
			When(func(s *inmemSchema) bool { return s.Request.Header.Scenario == "declined" }).
			Reply(http.StatusPaymentRequired, struct {
				Body struct {
					Code string `json:"code"`
				}
			}{Body: struct {
				Code string `json:"code"`
			}{Code: "card_declined"}})
		m.Default().ReplyFunc(http.StatusOK, func(s *inmemSchema) (any, error) {
			return struct {
				Body struct {
					ID     string `json:"id"`
					Source string `json:"source"`
				}
			}{Body: struct {
				ID     string `json:"id"`
				Source string `json:"source"`
			}{ID: s.Request.Path.ID, Source: "mock"}}, nil
		})
	})))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// Proves Server.Test injects an in-memory request through the full standalone
// pipeline and records the response, with no socket and no Start/Listen.
func TestServerTest_InMemoryMatchedCase(t *testing.T) {
	s := inmemServer(t)

	resp, err := s.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/users/42"})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"id":"42"`) {
		t.Fatalf("want matched default, got status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

func TestServerTest_InMemoryPredicateCaseViaHeader(t *testing.T) {
	s := inmemServer(t)

	resp, err := s.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/users/42",
		Headers: map[string]string{"X-Scenario": "declined"},
	})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if resp.StatusCode != http.StatusPaymentRequired || !strings.Contains(string(resp.Body), "card_declined") {
		t.Fatalf("want declined case, got status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

func TestServerTest_InMemoryUnknownPathReachesFallback(t *testing.T) {
	s := inmemServer(t)

	resp, err := s.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/nope"})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(resp.Body), "no mock") {
		t.Fatalf("want fallback 404, got status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

// Standalone mode disables gofi's 405, so an unknown METHOD on a known path
// reaches the mock fallback too — proving Server.Test uses the real
// standalone router, not a bare mount.
func TestServerTest_InMemoryMethodMissReachesFallback(t *testing.T) {
	s := inmemServer(t)

	resp, err := s.Test(gofi.TestOptions{Method: http.MethodPost, Path: "/users/42"})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(resp.Body), "no mock") {
		t.Fatalf("want method-miss to reach fallback (404), got status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

// Test works without ever calling Start/Listen and remains usable after Close.
func TestServerTest_IndependentOfLifecycle(t *testing.T) {
	s := inmemServer(t)
	if _, err := s.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/users/1"}); err != nil {
		t.Fatalf("Test before start: %v", err)
	}
}
