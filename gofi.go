package mock

import (
	"errors"
	"fmt"

	"github.com/michaelolof/gofi"
)

// serverRuntime is the shared, read-only context every compiled operation's
// handler closes over: where a miss goes, how a schema-validation failure
// is classified, and the server-level fake-data default.
type serverRuntime struct {
	fallback         Fallback
	validationPolicy ValidationErrorPolicy
	faker            FakerConfig
	responseFields   ResponseFields
	middleware       []DeliveryMiddleware
	behavior         *behaviorRuntime
	hooks            *hooksRuntime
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
	middleware := append(cloneMiddleware(rt.middleware), def.middleware...)
	if rt.behavior != nil {
		middleware = append(middleware, rt.behavior.middleware())
	}
	chain := chainDelivery(finalDeliveryNext, middleware...)
	return func(c gofi.Context) error {
		bound, err := def.bind(c)
		if err != nil {
			if rt.validationPolicy == ValidationErrorFallback && isRequestValidationFailure(err) {
				rt.hooks.decide(DecisionEvent{
					Kind:    DecisionFallback,
					Request: DecisionRequest{Method: c.Method(), Path: c.Path()},
					Detail:  "validation_fallback",
				})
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
			return rt.handleRuntimeError(err)
		}
		if result.kind == resolutionMiss {
			rt.hooks.decide(DecisionEvent{
				Kind:    DecisionFallback,
				Request: DecisionRequest{Method: req.Method, Path: req.Path},
				Detail:  "case_miss",
			})
			return rt.fallback.Serve(req, c)
		}
		rt.hooks.decide(DecisionEvent{
			Kind:      DecisionMatch,
			Request:   DecisionRequest{Method: req.Method, Path: req.Path},
			Operation: result.operation,
			Case:      result.caseMatch,
			Detail:    "matched",
		})

		if err := rt.applyFaker(&result); err != nil {
			return rt.handleRuntimeError(newRuntimeError(ErrorFaker, result.operation, result.caseMatch, err))
		}
		if err := rt.applyResponseFields(req, &result); err != nil {
			return err
		}
		ctx := buildDeliveryContext(newDeliveryControl(c), req, &result)
		if err := chain(ctx); err != nil {
			if ctx.control.hasTerminalOwnership() {
				rt.hooks.report(newRuntimeError(ErrorMiddleware, ctx.Operation, ctx.Case, err))
				return nil
			}
			return rt.handleRuntimeError(newRuntimeError(ErrorMiddleware, ctx.Operation, ctx.Case, err))
		}
		return nil
	}
}

func (rt *serverRuntime) handleRuntimeError(err error) error {
	rerr := newRuntimeError(ErrorMiddleware, OperationMatch{}, CaseMatch{}, err)
	rt.hooks.report(rerr)
	return gofi.NewHTTPError(httpStatusForKind(rerr.Kind), publicMessageForKind(rerr.Kind))
}

// applyFaker resolves any FakedValue wrapper in result.response.Value using
// its own explicit policy if it has one, else the matched case's policy, its
// operation's, or the server default — in that order. A plain (non-wrapped)
// reply value is faked in place under the same fallback chain, so
// Method[S].Fake/CaseBuilder.Fake affect ordinary Reply(...) values too, not
// only ones explicitly wrapped in Faked(...). No policy anywhere in that
// chain means no faker work at all.
func (rt *serverRuntime) applyFaker(result *resolvedCase) error {
	fallback := result.fakerPolicies
	if len(fallback) == 0 && rt.faker.Enabled {
		fallback = []FakePolicy{{Mode: rt.faker.Mode, Options: rt.faker.Options}}
	}

	if fr, ok := result.response.Value.(fakedResolver); ok {
		resolved, err := fr.resolveFaked(rt.faker.Engine, fallback)
		if err != nil {
			return err
		}
		result.response.Value = resolved
		return nil
	}

	if len(fallback) == 0 {
		return nil
	}
	resolved, err := fakeMergeAny(result.response.Value, rt.faker.Engine, fallback)
	if err != nil {
		return err
	}
	result.response.Value = resolved
	return nil
}

func (rt *serverRuntime) applyResponseFields(req *Request, result *resolvedCase) error {
	cfg := rt.responseFields
	if !cfg.Enabled {
		return nil
	}

	values := req.Headers.Values(cfg.Header)
	if len(values) == 0 {
		return nil
	}
	if len(values) > 1 {
		return badFieldHeader(fmt.Sprintf("%s must appear at most once", cfg.Header))
	}
	raw := []byte(values[0])
	if len(raw) > cfg.MaxBytes {
		return badFieldHeader(fmt.Sprintf("%s exceeds the %d-byte limit", cfg.Header, cfg.MaxBytes))
	}

	decoded, err := decodeFieldHeader(raw)
	if err != nil {
		return badFieldHeader(fmt.Sprintf("%s is invalid JSON: %v", cfg.Header, err))
	}

	patched, err := applyResponseFieldPatch(result.response.Value, result.fields, decoded)
	if err != nil {
		return badFieldHeader(err.Error())
	}
	result.response.Value = patched
	result.fieldInput = decoded
	return nil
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
func notFoundMiddleware(fallback Fallback, hooks *hooksRuntime) gofi.MiddlewareFunc {
	return func(c gofi.Context) error {
		err := c.Next()
		var httpErr *gofi.HTTPError
		if errors.As(err, &httpErr) && httpErr.Code == 404 {
			hooks.decide(DecisionEvent{
				Kind:    DecisionFallback,
				Request: DecisionRequest{Method: c.Method(), Path: c.Path()},
				Detail:  "router_not_found",
			})
			return fallback.Serve(newRequestSnapshot(c), c)
		}
		return err
	}
}

func httpStatusForKind(kind ErrorKind) int {
	switch kind {
	case ErrorValidation, ErrorFieldOverride:
		return 400
	case ErrorUpstream:
		return 502
	default:
		return 500
	}
}

func publicMessageForKind(kind ErrorKind) string {
	switch kind {
	case ErrorValidation:
		return "invalid request"
	case ErrorFieldOverride:
		return "invalid response field override"
	case ErrorUpstream:
		return "bad gateway"
	default:
		return "internal mock error"
	}
}
