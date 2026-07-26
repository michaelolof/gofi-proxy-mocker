package mock

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/michaelolof/gofi"
)

type fieldsProfile struct {
	Plan string `json:"plan"`
}

type fieldsBody struct {
	Name    string            `json:"name" faker:"name" validate:"required"`
	Role    string            `json:"role" validate:"required,oneof=basic pro"`
	Count   int               `json:"count"`
	Active  bool              `json:"active"`
	Note    string            `json:"note"`
	Tags    []string          `json:"tags"`
	Meta    map[string]string `json:"meta"`
	Ptr     *fieldsProfile    `json:"ptr"`
	Profile fieldsProfile     `json:"profile"`
}

type fieldsOK struct {
	Body fieldsBody `validate:"required"`
}

type fieldsSchema struct {
	Ok fieldsOK
}

func fieldsBase() fieldsOK {
	return fieldsOK{
		Body: fieldsBody{
			Name:   "Default",
			Role:   "basic",
			Count:  7,
			Active: true,
			Note:   "hello",
			Tags:   []string{"base"},
			Meta:   map[string]string{"env": "test"},
			Ptr:    &fieldsProfile{Plan: "starter"},
			Profile: fieldsProfile{
				Plan: "starter",
			},
		},
	}
}

func fieldsReq(path string, header string, value string) gofi.TestOptions {
	opts := gofi.TestOptions{Method: http.MethodGet, Path: path}
	if header != "" {
		opts.Headers = map[string]string{header: value}
	}
	return opts
}

func TestFields_DisabledIgnoresHeader(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("name")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(resp.Body), `"name":"Default"`) {
		t.Fatalf("want header ignored while disabled, got %s", resp.Body)
	}
}

func TestFields_EnabledDefaultAndCustomHeaderWork(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		s := newTestServer(t, Config{
			ResponseFields: ResponseFields{Enabled: true},
		}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
			m.ResponseFields("name")
			m.Default().Reply(http.StatusOK, fieldsBase())
		})))

		resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace"}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(resp.Body), `"name":"Grace"`) {
			t.Fatalf("want patched name, got %s", resp.Body)
		}
	})

	t.Run("custom", func(t *testing.T) {
		s := newTestServer(t, Config{
			ResponseFields: ResponseFields{Enabled: true, Header: "X-Debug-Fields"},
		}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
			m.ResponseFields("name")
			m.Default().Reply(http.StatusOK, fieldsBase())
		})))

		resp, err := s.router.Test(fieldsReq("/x", "X-Debug-Fields", `{"name":"Grace"}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(resp.Body), `"name":"Grace"`) {
			t.Fatalf("want patched name, got %s", resp.Body)
		}
	})
}

func TestFields_ScalarNestedArrayMapPointerAndNullMatrix(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("count", "active", "note", "tags", "meta", "ptr", "profile.plan")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"count":0,"active":false,"note":"","tags":["a","b"],"meta":{"x":"1"},"ptr":null,"profile":{"plan":"enterprise"}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := string(resp.Body)
	for _, want := range []string{
		`"count":0`,
		`"active":false`,
		`"note":""`,
		`"tags":["a","b"]`,
		`"meta":{"x":"1"}`,
		`"ptr":null`,
		`"profile":{"plan":"enterprise"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("want %s in %s", want, body)
		}
	}
}

func TestFields_OperationCaseNarrowingAndWildcard(t *testing.T) {
	t.Run("narrowing", func(t *testing.T) {
		s := newTestServer(t, Config{
			ResponseFields: ResponseFields{Enabled: true},
		}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
			m.ResponseFields("name", "profile.plan")
			m.Default().ResponseFields("profile.plan").Reply(http.StatusOK, fieldsBase())
		})))

		resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace"}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("want 400 for narrowed-out field, got %d: %s", resp.StatusCode, resp.Body)
		}

		resp, err = s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"profile":{"plan":"enterprise"}}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"plan":"enterprise"`) {
			t.Fatalf("want narrowed field accepted, got %d: %s", resp.StatusCode, resp.Body)
		}
	})

	t.Run("wildcard", func(t *testing.T) {
		s := newTestServer(t, Config{
			ResponseFields: ResponseFields{Enabled: true},
		}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
			m.ResponseFields("*")
			m.Default().Reply(http.StatusOK, fieldsBase())
		})))

		resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace","count":0,"profile":{"plan":"enterprise"}}`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"name":"Grace"`) || !strings.Contains(string(resp.Body), `"count":0`) {
			t.Fatalf("want wildcard patches applied, got %d: %s", resp.StatusCode, resp.Body)
		}
	})
}

func TestFields_InvalidInputsReturn400(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true, MaxBytes: 16},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("name", "count", "profile.plan")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))

	cases := []struct {
		name   string
		header string
	}{
		{"oversized", `{"name":"abcdefghijklmnop"}`},
		{"malformed", `{"name"`},
		{"trailing", `{"name":"x"} true`},
		{"non-object", `["x"]`},
		{"duplicate", `{"name":"a","name":"b"}`},
		{"unknown", `{"missing":"x"}`},
		{"disallowed", `{"role":"pro"}`},
		{"type-invalid", `{"count":"oops"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", tc.header))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("want 400, got %d: %s", resp.StatusCode, resp.Body)
			}
		})
	}
}

func TestFields_StatusHeadersDelayAndNonBodyFieldsCannotChange(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("*")
		m.Default().Headers(http.Header{"X-Base": []string{"1"}}).Reply(http.StatusOK, fieldsBase())
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"status":500,"Header":{"X-Base":"2"}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("want 400, got %d: %s", resp.StatusCode, resp.Body)
	}

	resp, err = s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header("X-Base") != "1" {
		t.Fatalf("status/headers must remain unchanged, got %d headers=%v", resp.StatusCode, resp.HeaderMap)
	}
}

func TestFields_PatchedResponseStillUsesGofiValidation(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("role")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"role":"pro"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want valid patched value accepted, got %d: %s", resp.StatusCode, resp.Body)
	}

	resp, err = s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"role":"enterprise"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("want response validation failure surfaced as 500, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestFields_StaticFixtureRemainsIsolatedAcrossConcurrentPatches(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("name")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"User`+string(rune('A'+i))+`"}`))
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if resp.StatusCode != http.StatusOK {
				t.Errorf("unexpected status %d: %s", resp.StatusCode, resp.Body)
			}
		}(i)
	}
	wg.Wait()

	resp, err := s.router.Test(fieldsReq("/x", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(resp.Body), `"name":"Default"`) {
		t.Fatalf("base fixture must remain unchanged, got %s", resp.Body)
	}
}

func TestFields_ProductionModeRejectsEnabledResponseFields(t *testing.T) {
	_, err := New(Config{
		Production:     true,
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("name")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))
	if err == nil || !strings.Contains(err.Error(), "disabled in production mode") {
		t.Fatalf("want production rejection, got %v", err)
	}
}

func TestFields_StaticUnknownPathRejectedAtStartupAndDynamicUnknownAtRuntime(t *testing.T) {
	_, err := New(Config{}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("missing")
		m.Default().Reply(http.StatusOK, fieldsBase())
	})))
	if err == nil || !strings.Contains(err.Error(), "unknown JSON field") {
		t.Fatalf("want startup validation error, got %v", err)
	}

	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.ResponseFields("missing")
		m.Default().ReplyFunc(http.StatusOK, func(*fieldsSchema) (any, error) {
			return fieldsBase(), nil
		})
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"missing":"x"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("want runtime 400, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestFields_PatchesRunAfterFaker(t *testing.T) {
	s := newTestServer(t, Config{
		ResponseFields: ResponseFields{Enabled: true},
	}, Route("/x", GET(fieldsSchema{}, func(m *Method[fieldsSchema]) {
		m.Fake(TaggedFields())
		m.ResponseFields("name")
		base := fieldsBase()
		base.Body.Name = ""
		m.Default().Reply(http.StatusOK, base)
	})))

	resp, err := s.router.Test(fieldsReq("/x", "X-Mock-Fields", `{"name":"Grace"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"name":"Grace"`) {
		t.Fatalf("want response-field patch to win after faker, got %d: %s", resp.StatusCode, resp.Body)
	}
}
