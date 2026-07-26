package mock

import (
	"net/http"
	"strings"
	"testing"

	"github.com/michaelolof/gofi"
)

type gofiTestOK struct {
	Body struct {
		Source string `json:"source"`
	}
}

type gofiTestSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id"`
		}
	}
	Ok gofiTestOK
}

func replyFrom(source string) func(m *Method[gofiTestSchema]) {
	return func(m *Method[gofiTestSchema]) {
		m.Default().Reply(http.StatusOK, gofiTestOK{Body: struct {
			Source string `json:"source"`
		}{Source: source}})
	}
}

func newTestServer(t *testing.T, config Config, routes ...Routes) *Server {
	t.Helper()
	s, err := New(config, routes...)
	if err != nil {
		t.Fatalf("unexpected New error: %v", err)
	}
	return s
}

func TestGofi_StaticParamCatchAllAndPrecedence(t *testing.T) {
	s := newTestServer(t, Config{}, Group("",
		Route("/users/static", GET(gofiTestSchema{}, replyFrom("static"))),
		Route("/users/:id", GET(gofiTestSchema{}, replyFrom("param"))),
		Route("/files/*path", GET(gofiTestSchema{}, replyFrom("catchall"))),
	))

	cases := []struct {
		name string
		path string
		want string
	}{
		{"static wins over param", "/users/static", "static"},
		{"param matches otherwise", "/users/42", "param"},
		{"catch-all matches deep paths", "/files/a/b/c.txt", "catchall"},
	}
	for _, c := range cases {
		resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: c.path})
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", c.name, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: want 200, got %d (%s)", c.name, resp.StatusCode, resp.Body)
		}
		want := `"source":"` + c.want + `"`
		if !strings.Contains(string(resp.Body), want) {
			t.Fatalf("%s: want body containing %s, got %s", c.name, want, resp.Body)
		}
	}
}

func TestGofi_SlashRedirect(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/users", GET(gofiTestSchema{}, replyFrom("users"))))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/users/"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("want a redirect status for the trailing-slash variant, got %d", resp.StatusCode)
	}
}

func TestGofi_EveryMethodHelperBindsCorrectSchema(t *testing.T) {
	helpers := map[string]RouteMethod{
		http.MethodGet:     GET(gofiTestSchema{}, replyFrom("get")),
		http.MethodPost:    POST(gofiTestSchema{}, replyFrom("post")),
		http.MethodPut:     PUT(gofiTestSchema{}, replyFrom("put")),
		http.MethodPatch:   PATCH(gofiTestSchema{}, replyFrom("patch")),
		http.MethodDelete:  DELETE(gofiTestSchema{}, replyFrom("delete")),
		http.MethodHead:    HEAD(gofiTestSchema{}, replyFrom("head")),
		http.MethodOptions: OPTIONS(gofiTestSchema{}, replyFrom("options")),
	}

	var methods []RouteMethod
	for _, rm := range helpers {
		methods = append(methods, rm)
	}
	s := newTestServer(t, Config{}, Route("/x", methods...))

	for method := range helpers {
		resp, err := s.router.Test(gofi.TestOptions{Method: method, Path: "/x"})
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", method, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: want 200, got %d", method, resp.StatusCode)
		}
	}
}

func TestGofi_UnknownPathReachesFallback(t *testing.T) {
	var fallbackRan bool
	s := newTestServer(t, Config{
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			fallbackRan = true
			return c.SendString(http.StatusNotFound, "custom fallback")
		}),
	}, Route("/known", GET(gofiTestSchema{}, replyFrom("known"))))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/totally-unknown"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fallbackRan {
		t.Fatal("fallback did not run for an unknown path")
	}
	if resp.StatusCode != http.StatusNotFound || string(resp.Body) != "custom fallback" {
		t.Fatalf("got status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

func TestGofi_UnknownMethodReachesFallbackInStandaloneMode(t *testing.T) {
	var fallbackRan bool
	s := newTestServer(t, Config{
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			fallbackRan = true
			return c.SendString(http.StatusNotFound, "method miss -> fallback")
		}),
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodPost, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fallbackRan {
		t.Fatal("fallback did not run for a method miss in standalone mode")
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404 (not gofi's built-in 405), got %d", resp.StatusCode)
	}
}

func TestGofi_RegisteredRouteCaseMissReachesFallback(t *testing.T) {
	var fallbackRan bool
	s := newTestServer(t, Config{
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			fallbackRan = true
			return c.SendString(http.StatusNotFound, "case miss -> fallback")
		}),
	}, Route("/x", GET(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
		m.Case("never").When(func(s *gofiTestSchema) bool { return false }).
			Reply(http.StatusOK, gofiTestOK{})
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fallbackRan {
		t.Fatal("fallback did not run for a registered-route case miss")
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("got status %d", resp.StatusCode)
	}
}

type validationTestSchema struct {
	Request struct {
		Query struct {
			Required string `json:"required" validate:"required"`
		}
	}
	Ok gofiTestOK
}

func TestGofi_ValidationErrorReturnedByDefault(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(validationTestSchema{}, func(m *Method[validationTestSchema]) {
		m.Default().Reply(http.StatusOK, gofiTestOK{})
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"}) // missing required query
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("want a 4xx validation error by default, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func TestGofi_ValidationErrorFallsBackInPartialMockMode(t *testing.T) {
	var fallbackRan bool
	s := newTestServer(t, Config{
		ValidationErrors: ValidationErrorFallback,
		Fallback: CustomFallback(func(req *Request, c gofi.Context) error {
			fallbackRan = true
			return c.SendString(http.StatusBadGateway, "proxied instead")
		}),
	}, Route("/x", GET(validationTestSchema{}, func(m *Method[validationTestSchema]) {
		m.Default().Reply(http.StatusOK, gofiTestOK{})
	})))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"}) // missing required query
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fallbackRan {
		t.Fatal("want a request validation failure to reach fallback in partial-mock mode")
	}
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

func TestGofi_BasePathComposition(t *testing.T) {
	s := newTestServer(t, Config{BasePath: "/api/v1"}, Route("/users/:id", GET(gofiTestSchema{}, replyFrom("base"))))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/api/v1/users/1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("base path composition failed: status=%d body=%s", resp.StatusCode, resp.Body)
	}
}

func TestGofi_OperationMetadataReachesGofiInfo(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
		m.Info(Operation{ID: "getX", Summary: "Get X", Tags: []string{"x"}})
		m.Default().Reply(http.StatusOK, gofiTestOK{})
	})))

	doc := gofi.OpenAPISpec(s.router, gofi.DocsOptions{Info: gofi.DocsInfoOptions{Title: "T", Version: "1"}})
	op, ok := (*doc.Paths)["/x"]["get"]
	if !ok {
		t.Fatalf("operation not present in OpenAPI doc: %+v", doc.Paths)
	}
	if op.OperationId != "getX" || op.Summary != "Get X" {
		t.Fatalf("got %+v", op)
	}
}

// TestGofi_CrossPatternRadixConflictBecomesAConfigurationError proves a
// gofi radix-tree panic — a conflict only visible once two independently
// valid patterns are inserted into the same tree, which single-pattern
// registry validation can't see — is recovered into an ordinary error
// rather than crashing the caller.
func TestGofi_CrossPatternRadixConflictBecomesAConfigurationError(t *testing.T) {
	_, err := New(Config{}, Group("",
		Route("/a/:id", GET(gofiTestSchema{}, replyFrom("id"))),
		Route("/a/:other/x", GET(gofiTestSchema{}, replyFrom("other"))),
	))
	if err == nil {
		t.Fatal("want a configuration error for a cross-pattern radix conflict")
	}
}
