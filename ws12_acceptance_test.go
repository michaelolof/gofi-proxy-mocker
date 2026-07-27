package mock_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	acceptanceapp "github.com/michaelolof/gofi-proxy-mocker/examples/acceptanceapp/app"
)

func TestWS12_AcceptanceApplication(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream", "1")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/payments/123":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"source":"upstream-post"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/payments/123":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"source":"upstream-get"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/orders/9":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"source":"upstream-order"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"source":"upstream-miss"}`))
		}
	}))
	defer upstream.Close()

	server, err := acceptanceapp.New(upstream.URL)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	addr, err := server.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		_ = server.Close(context.Background())
	})

	client := &http.Client{Timeout: 2 * time.Second}
	baseURL := "http://" + string(addr)

	t.Run("matching scenario returns local mock with generated trace id", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodPost, baseURL+"/payments/123", `{"amount":100}`, map[string]string{
			"Content-Type": "application/json",
			"X-Scenario":   "declined",
		})
		if resp.StatusCode != http.StatusPaymentRequired {
			t.Fatalf("want 402, got %d: %s", resp.StatusCode, body)
		}
		var payload struct {
			Code    string `json:"code"`
			TraceID string `json:"trace_id"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal: %v body=%s", err, body)
		}
		if payload.Code != "card_declined" || payload.TraceID == "" {
			t.Fatalf("want mocked declined payload with generated trace id, got %+v", payload)
		}
	})

	t.Run("ordinary post proxies upstream", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodPost, baseURL+"/payments/123", `{"amount":100}`, map[string]string{
			"Content-Type": "application/json",
		})
		if resp.StatusCode != http.StatusCreated || !strings.Contains(string(body), `"source":"upstream-post"`) || resp.Header.Get("X-Upstream") != "1" {
			t.Fatalf("want upstream POST, got status=%d headers=%v body=%s", resp.StatusCode, resp.Header, body)
		}
	})

	t.Run("get payment proxies upstream", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodGet, baseURL+"/payments/123", "", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"source":"upstream-get"`) {
			t.Fatalf("want upstream GET payment, got status=%d body=%s", resp.StatusCode, body)
		}
	})

	t.Run("unknown path proxies upstream", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodGet, baseURL+"/orders/9", "", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"source":"upstream-order"`) {
			t.Fatalf("want upstream GET order, got status=%d body=%s", resp.StatusCode, body)
		}
	})

	t.Run("retry behavior yields failures then selected mock", func(t *testing.T) {
		for i, want := range []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusPaymentRequired} {
			resp, body := mustDo(t, client, http.MethodPost, baseURL+"/payments/123", `{"amount":100}`, map[string]string{
				"Content-Type":    "application/json",
				"X-Scenario":      "declined",
				"X-Mock-Behavior": "retry",
				"X-Mock-Session":  "acc-1",
			})
			if resp.StatusCode != want {
				t.Fatalf("attempt %d want %d, got %d: %s", i+1, want, resp.StatusCode, body)
			}
		}
	})

	t.Run("response field override changes allowed typed body field", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodPost, baseURL+"/payments/123", `{"amount":100}`, map[string]string{
			"Content-Type":  "application/json",
			"X-Scenario":    "declined",
			"X-Mock-Fields": `{"code":"insufficient_funds"}`,
		})
		if resp.StatusCode != http.StatusPaymentRequired || !strings.Contains(string(body), `"code":"insufficient_funds"`) {
			t.Fatalf("want overridden code, got status=%d body=%s", resp.StatusCode, body)
		}
	})

	t.Run("docs ui is served", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodGet, baseURL+"/docs", "", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "SwaggerUI") {
			t.Fatalf("want docs UI, got status=%d body=%s", resp.StatusCode, snippet(body))
		}
	})

	t.Run("openapi includes payments colon path", func(t *testing.T) {
		resp, body := mustDo(t, client, http.MethodGet, baseURL+"/docs/q/openapi", "", nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"/payments/:id"`) {
			t.Fatalf("want colon-style payments path in spec, got status=%d body=%s", resp.StatusCode, snippet(body))
		}
	})
}

func mustDo(t *testing.T, client *http.Client, method string, url string, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do(%s %s): %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return resp, data
}

func snippet(body []byte) string {
	if len(body) <= 120 {
		return string(body)
	}
	return string(body[:120])
}
