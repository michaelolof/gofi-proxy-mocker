package mock

import (
	"errors"
	"fmt"

	"github.com/michaelolof/gofi"
)

// serverRuntime is the shared, read-only context every compiled operation's
// handler closes over: where a miss goes, and how a schema-validation
// failure is classified.
type serverRuntime struct {
	fallback         Fallback
	validationPolicy ValidationErrorPolicy
}

// registerOperation installs exactly one gofi handler for def. gofi's own
// radix tree panics on certain cross-pattern conflicts (e.g. a catch-all
// colliding with a sibling route) that single-pattern validation in the
// registry can't see in isolation; that panic is recovered here and turned
// into an ordinary configuration error instead of crashing the caller.
func registerOperation(router gofi.Router, def *operationDefinition, rt *serverRuntime) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = configErr(def.key.method, def.key.pattern, "", fmt.Sprintf("gofi rejected this route: %v", r))
		}
	}()

	router.Method(def.key.method, def.key.pattern, gofi.RouteOptions{
		Info:    compileInfo(def.info),
		Schema:  def.newSchema(),
		Handler: rt.handler(def),
	})
	return nil
}

func compileInfo(o Operation) gofi.Info {
	return gofi.Info{
		Hidden:      o.Hidden,
		OperationId: o.ID,
		Summary:     o.Summary,
		Description: o.Description,
		Deprecated:  o.Deprecated,
		Tags:        o.Tags,
	}
}

// handler binds the request, resolves it against def's ordered cases, and
// either delivers the matched response or hands the request to the
// fallback. A schema-validation failure is either returned as-is (the safe
// default) or, in explicit partial-mock mode, treated as a miss when it is
// specifically a request validation failure rather than a programming or
// server-side error.
func (rt *serverRuntime) handler(def *operationDefinition) gofi.HandlerFunc {
	return func(c gofi.Context) error {
		bound, err := def.bind(c)
		if err != nil {
			if rt.validationPolicy == ValidationErrorFallback && isRequestValidationFailure(err) {
				return rt.fallback.Serve(newRequestSnapshot(c), c)
			}
			// gofi's default error handler only special-cases *gofi.HTTPError;
			// a bare validation error would otherwise fall through to an
			// unclassified 500. A request validation failure is the client's
			// fault, so it is remapped to 400 here; anything else (a
			// programming/configuration error) is left as-is.
			if isRequestValidationFailure(err) {
				return gofi.NewHTTPError(400, err.Error())
			}
			return err
		}

		req := newRequestSnapshot(c)
		result, err := resolveOperation(def, req, bound)
		if err != nil {
			return err
		}
		if result.kind == resolutionMiss {
			return rt.fallback.Serve(req, c)
		}
		return deliverResponse(c, result.response)
	}
}

// deliverResponse waits out the resolved delay (if any), applies static
// headers, and sends the response through gofi's own schema-validated
// serialization.
func deliverResponse(c gofi.Context, rv ResponseValue) error {
	if err := waitDelay(c.Context(), rv.Delay); err != nil {
		return err
	}
	for k, vals := range rv.Headers {
		for _, v := range vals {
			c.Writer().Header().Add(k, v)
		}
	}
	return c.Send(rv.Status, rv.Value)
}

// isRequestValidationFailure reports whether err is specifically a request
// validation failure (bad/missing client input), as opposed to a
// programming or configuration error (e.g. a schema not registered
// correctly), using gofi's exported ValidationError classification rather
// than matching error text.
func isRequestValidationFailure(err error) bool {
	var verr gofi.ValidationError
	return errors.As(err, &verr) && verr.Type() == gofi.RequestErr
}

// notFoundMiddleware intercepts gofi's terminal 404 — reached for both an
// unknown path and, once MethodNotAllowed is disabled, an unknown method —
// and hands it to fallback. A response a case deliberately sent with a 404
// status is not affected: that path returns a nil error from c.Next(), so
// this middleware only ever acts on gofi's own router-miss error.
func notFoundMiddleware(fallback Fallback) gofi.MiddlewareFunc {
	return func(c gofi.Context) error {
		err := c.Next()
		var httpErr *gofi.HTTPError
		if errors.As(err, &httpErr) && httpErr.Code == 404 {
			return fallback.Serve(newRequestSnapshot(c), c)
		}
		return err
	}
}
