package mock

import (
	"net/http"
	"strings"
	"testing"

	"github.com/michaelolof/gofi"
)

func fiveOperationRoutes() Routes {
	return Group("/users",
		Route("",
			GET(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
				m.Info(Operation{ID: "listUsers", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, gofiTestOK{})
			}),
			POST(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
				m.Info(Operation{ID: "createUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusCreated, gofiTestOK{})
			}),
		),
		Route("/:id",
			GET(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
				m.Info(Operation{ID: "getUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, gofiTestOK{})
			}),
			PATCH(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
				m.Info(Operation{ID: "updateUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, gofiTestOK{})
			}),
			DELETE(gofiTestSchema{}, func(m *Method[gofiTestSchema]) {
				m.Info(Operation{ID: "deleteUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusNoContent, gofiTestOK{})
			}),
		),
	)
}

func TestDocs_OpenAPIIncludesEveryOperationOnceWithMetadata(t *testing.T) {
	s := newTestServer(t, Config{}, fiveOperationRoutes())

	doc := s.OpenAPISpec(gofi.DocsOptions{Info: gofi.DocsInfoOptions{Title: "Users", Version: "1.0"}})
	if doc.Paths == nil {
		t.Fatal("no paths in OpenAPI doc")
	}

	listPath, ok := (*doc.Paths)["/users"]
	if !ok {
		t.Fatalf("missing /users path: %+v", *doc.Paths)
	}
	if _, ok := listPath["get"]; !ok {
		t.Fatal("missing GET /users")
	}
	if _, ok := listPath["post"]; !ok {
		t.Fatal("missing POST /users")
	}

	idPath, ok := (*doc.Paths)["/users/:id"]
	if !ok {
		t.Fatalf("missing /users/:id path (canonical colon syntax, D-08): %+v", *doc.Paths)
	}
	for _, method := range []string{"get", "patch", "delete"} {
		op, ok := idPath[method]
		if !ok {
			t.Fatalf("missing %s /users/:id", method)
		}
		if op.OperationId == "" {
			t.Fatalf("%s /users/:id missing operationId", method)
		}
	}

	total := len(listPath) + len(idPath)
	if total != 5 {
		t.Fatalf("want 5 total operations, got %d", total)
	}
}

func TestDocs_UIAndSpecRoutesAreServed(t *testing.T) {
	s := newTestServer(t, Config{
		Docs: Docs{Enabled: true, Title: "Test API", Version: "1.0", Path: "/docs"},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))

	uiResp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/docs"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if uiResp.StatusCode != http.StatusOK || !strings.Contains(string(uiResp.Body), "SwaggerUI") {
		t.Fatalf("want the Swagger UI served at /docs, got status=%d body-snippet=%q", uiResp.StatusCode, firstN(string(uiResp.Body), 80))
	}

	specResp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/docs/q/openapi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if specResp.StatusCode != http.StatusOK || !strings.Contains(string(specResp.Body), `"/x"`) {
		t.Fatalf("want the JSON spec served at /docs/q/openapi and to include /x, got status=%d body=%s", specResp.StatusCode, specResp.Body)
	}
}

func TestDocs_CustomSpecPathIsServedIndependentlyFromUIPath(t *testing.T) {
	s := newTestServer(t, Config{
		Docs: Docs{
			Enabled:  true,
			Title:    "Test API",
			Version:  "1.0",
			Path:     "/reference",
			SpecPath: "/openapi.json",
		},
	}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))

	uiResp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/reference"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if uiResp.StatusCode != http.StatusOK || !strings.Contains(string(uiResp.Body), "/openapi.json") {
		t.Fatalf("want docs UI served at /reference and pointing at /openapi.json, got status=%d body=%s", uiResp.StatusCode, firstN(string(uiResp.Body), 120))
	}

	specResp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/openapi.json"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if specResp.StatusCode != http.StatusOK || !strings.Contains(string(specResp.Body), `"/x"`) {
		t.Fatalf("want the JSON spec served at /openapi.json and to include /x, got status=%d body=%s", specResp.StatusCode, specResp.Body)
	}
}

func TestDocs_UITemplateSelection(t *testing.T) {
	cases := []struct {
		ui       DocsUI
		contains string
	}{
		{DocsUISwagger, "SwaggerUI"},
		{DocsUIScalar, "@scalar"},
		{DocsUIRedocly, "Redoc"},
		{DocsUIRapiDoc, "rapi-doc"},
		{DocsUIStoplight, "elements-api"},
	}
	for _, c := range cases {
		s := newTestServer(t, Config{
			Docs: Docs{Enabled: true, Path: "/docs", UI: c.ui},
		}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))

		resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/docs"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(string(resp.Body), c.contains) {
			t.Errorf("UI %d: want body to contain %q", c.ui, c.contains)
		}
	}
}

func TestDocs_PathCollisionWithMockRouteIsRejected(t *testing.T) {
	_, err := New(Config{
		Docs: Docs{Enabled: true, Path: "/docs"},
	}, Route("/docs", GET(gofiTestSchema{}, replyFrom("x"))))
	if err == nil {
		t.Fatal("want a deterministic error when a mock route collides with the docs path")
	}
}

func TestDocs_SpecPathCollisionWithMockRouteIsRejected(t *testing.T) {
	_, err := New(Config{
		Docs: Docs{Enabled: true, Path: "/docs", SpecPath: "/openapi.json"},
	}, Route("/openapi.json", GET(gofiTestSchema{}, replyFrom("x"))))
	if err == nil {
		t.Fatal("want a deterministic error when a mock route collides with the spec path")
	}
}

func TestDocs_DisabledByDefaultDoesNotRegisterAnyDocsRoute(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/x", GET(gofiTestSchema{}, replyFrom("x"))))
	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/docs"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode == http.StatusOK {
		t.Fatal("docs must not be served unless Config.Docs.Enabled is set")
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
