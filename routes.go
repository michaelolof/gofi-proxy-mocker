package mock

import "errors"

// Routes is a composable route declaration: a Group, a Route, or a
// middleware-wrapped set of routes. The unexported apply method both seals
// the interface (only this package can implement it) and is how a Routes
// value expands itself into a registry.
type Routes interface {
	apply(r *registry, ctx routeContext) error
}

// Group nests routes under a common path prefix. Prefixes join with exactly
// one '/' regardless of how the caller punctuates them.
func Group(prefix string, routes ...Routes) Routes {
	return groupRoutes{prefix: prefix, routes: routes}
}

type groupRoutes struct {
	prefix string
	routes []Routes
}

func (g groupRoutes) apply(r *registry, ctx routeContext) error {
	next := routeContext{
		prefix:     joinPath(ctx.prefix, g.prefix),
		middleware: ctx.middleware,
	}
	var errs []error
	for _, rt := range g.routes {
		if rt == nil {
			errs = append(errs, configFieldErr("routes", "a nil Routes value was passed to Group"))
			continue
		}
		if err := rt.apply(r, next); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Route declares one path pattern carrying one or more HTTP method
// operations. Two methods on the same Route (e.g. GET and POST) register as
// two independent gofi operations; several cases on one method still
// register as exactly one gofi operation.
func Route(pattern string, methods ...RouteMethod) Routes {
	return routeRoutes{pattern: pattern, methods: methods}
}

type routeRoutes struct {
	pattern string
	methods []RouteMethod
}

func (rt routeRoutes) apply(r *registry, ctx routeContext) error {
	full := joinPath(ctx.prefix, rt.pattern)
	normalized, err := normalizePattern(full)
	if err != nil {
		return err
	}

	var errs []error
	for _, m := range rt.methods {
		if m == nil {
			errs = append(errs, configErr("", normalized, "", "a nil RouteMethod was passed to Route"))
			continue
		}
		mc := methodContext{pattern: normalized, middleware: ctx.middleware}
		def, err := m.compile(mc)
		r.register(def, err)
	}
	return errors.Join(errs...)
}

// WithMiddleware wraps routes with delivery middleware applied to every
// matched response beneath them, outer-to-inner with any enclosing
// WithMiddleware calls.
func WithMiddleware(middleware DeliveryMiddleware, routes ...Routes) Routes {
	return middlewareRoutes{middleware: middleware, routes: routes}
}

type middlewareRoutes struct {
	middleware DeliveryMiddleware
	routes     []Routes
}

func (w middlewareRoutes) apply(r *registry, ctx routeContext) error {
	combined := make([]DeliveryMiddleware, 0, len(ctx.middleware)+1)
	combined = append(combined, ctx.middleware...)
	combined = append(combined, w.middleware)
	next := routeContext{prefix: ctx.prefix, middleware: combined}

	var errs []error
	for _, rt := range w.routes {
		if rt == nil {
			errs = append(errs, configFieldErr("routes", "a nil Routes value was passed to WithMiddleware"))
			continue
		}
		if err := rt.apply(r, next); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
