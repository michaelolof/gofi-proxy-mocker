package mock

import (
	"net/http"
	"testing"
)

type routeTestSchema struct {
	Request struct {
		Path struct {
			ID string
		}
	}
}

func okReply[S any](m *Method[S]) {
	m.Default().Reply(http.StatusOK, struct{}{})
}

func compileOne(t *testing.T, rt Routes) []operationDefinition {
	t.Helper()
	r := newRegistry()
	r.add(rt)
	ops, _, err := r.freeze(freezeOptions{})
	if err != nil {
		t.Fatalf("unexpected freeze error: %v", err)
	}
	return ops
}

func TestPathJoining_NestedGroupsAndBasePath(t *testing.T) {
	rt := Group("/api", Group("/v1", Route("/users/:id", GET(routeTestSchema{}, okReply))))

	r := newRegistry()
	r.add(rt)
	ops, _, err := r.freeze(freezeOptions{basePath: "/mock"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ops) != 1 || ops[0].key.pattern != "/mock/api/v1/users/:id" {
		t.Fatalf("got %+v", ops)
	}
}

func TestPathJoining_RootRouteAndTrailingSlashes(t *testing.T) {
	cases := []struct {
		group, route, want string
	}{
		{"", "", "/"},
		{"/api/", "/users", "/api/users"},
		{"/api", "users", "/api/users"},
		{"/api/", "users", "/api/users"},
		{"", "/users", "/users"},
	}
	for _, c := range cases {
		var rt Routes
		if c.group == "" {
			rt = Route(c.route, GET(routeTestSchema{}, okReply))
		} else {
			rt = Group(c.group, Route(c.route, GET(routeTestSchema{}, okReply)))
		}
		ops := compileOne(t, rt)
		if len(ops) != 1 || ops[0].key.pattern != c.want {
			t.Fatalf("group=%q route=%q: want %q got %+v", c.group, c.route, c.want, ops)
		}
	}
}

func TestPathJoining_ParamsAndCatchAlls(t *testing.T) {
	rt := Group("/files", Route("/*path", GET(routeTestSchema{}, okReply)))
	ops := compileOne(t, rt)
	if len(ops) != 1 || ops[0].key.pattern != "/files/*path" {
		t.Fatalf("got %+v", ops)
	}
}

func TestPathJoining_CurlyBraceSugarNormalizesToColon(t *testing.T) {
	rt := Route("/users/{id}", GET(routeTestSchema{}, okReply))
	ops := compileOne(t, rt)
	if ops[0].key.pattern != "/users/:id" {
		t.Fatalf("got %q", ops[0].key.pattern)
	}
}

func TestPathJoining_CatchAllMustBeLastSegment(t *testing.T) {
	r := newRegistry()
	r.add(Route("/files/*path/extra", GET(routeTestSchema{}, okReply)))
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("expected an error for a non-terminal catch-all")
	}
}

func TestPathJoining_DuplicateParamNameRejected(t *testing.T) {
	r := newRegistry()
	r.add(Route("/users/:id/orders/:id", GET(routeTestSchema{}, okReply)))
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("expected an error for a duplicate parameter name")
	}
}

func TestEveryHTTPMethodHelper(t *testing.T) {
	helpers := []struct {
		name string
		want string
		rm   RouteMethod
	}{
		{"GET", http.MethodGet, GET(routeTestSchema{}, okReply)},
		{"POST", http.MethodPost, POST(routeTestSchema{}, okReply)},
		{"PUT", http.MethodPut, PUT(routeTestSchema{}, okReply)},
		{"PATCH", http.MethodPatch, PATCH(routeTestSchema{}, okReply)},
		{"DELETE", http.MethodDelete, DELETE(routeTestSchema{}, okReply)},
		{"HEAD", http.MethodHead, HEAD(routeTestSchema{}, okReply)},
		{"OPTIONS", http.MethodOptions, OPTIONS(routeTestSchema{}, okReply)},
		{"METHOD lowercase normalizes", "PROPFIND", METHOD("propfind", routeTestSchema{}, okReply)},
	}
	for _, h := range helpers {
		ops := compileOne(t, Route("/x", h.rm))
		if ops[0].key.method != h.want {
			t.Errorf("%s: want method %q got %q", h.name, h.want, ops[0].key.method)
		}
	}
}

func TestWithMiddleware_OuterToInnerOrder(t *testing.T) {
	var calls []string
	outer := DeliveryMiddleware(func(c *DeliveryContext, next DeliveryNext) error {
		calls = append(calls, "outer")
		return next(c)
	})
	inner := DeliveryMiddleware(func(c *DeliveryContext, next DeliveryNext) error {
		calls = append(calls, "inner")
		return next(c)
	})

	rt := WithMiddleware(outer, WithMiddleware(inner, Route("/x", GET(routeTestSchema{}, okReply))))
	ops := compileOne(t, rt)

	if len(ops[0].middleware) != 2 {
		t.Fatalf("want 2 middleware, got %d", len(ops[0].middleware))
	}
	// Invoke both stored middleware directly to confirm declared order.
	_ = ops[0].middleware[0](nil, func(*DeliveryContext) error { return nil })
	_ = ops[0].middleware[1](nil, func(*DeliveryContext) error { return nil })
	if len(calls) != 2 || calls[0] != "outer" || calls[1] != "inner" {
		t.Fatalf("want [outer inner], got %v", calls)
	}
}

func TestRoutes_ReusableDomainFunction(t *testing.T) {
	usersRoutes := func() Routes {
		return Group("/users",
			Route("", GET(routeTestSchema{}, okReply)),
			Route("/:id", GET(routeTestSchema{}, okReply)),
		)
	}

	r := newRegistry()
	r.add(usersRoutes())
	ops, _, err := r.freeze(freezeOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("want 2 operations, got %d", len(ops))
	}
}

func TestRoutes_NilEntriesAreConfigurationErrorsNotPanics(t *testing.T) {
	r := newRegistry()
	r.add(nil)
	if _, _, err := r.freeze(freezeOptions{}); err == nil {
		t.Fatal("expected an error for a nil Routes value")
	}

	r2 := newRegistry()
	r2.add(Route("/x", nil))
	if _, _, err := r2.freeze(freezeOptions{}); err == nil {
		t.Fatal("expected an error for a nil RouteMethod value")
	}
}
