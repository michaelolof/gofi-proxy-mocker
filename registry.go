package mock

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/michaelolof/gofi"
)

// operationKey uniquely identifies one HTTP operation: a normalized method
// and route pattern.
type operationKey struct {
	method  string
	pattern string
}

// caseDefinition is the frozen, type-erased shape of one declared case.
// Predicate/reply evaluation still happens through evaluate/respond, which
// close over the case's concrete schema type from the moment it was
// declared, so no generic type needs to be "recovered" later.
type caseDefinition struct {
	name           string
	tags           []string
	isDefault      bool
	unconditional  bool // true when this case has no predicates (including Default)
	responseFields []string
	fakerPolicies  []FakePolicy
	headers        http.Header
	delay          time.Duration

	// evaluate runs every predicate for this case, in declaration order,
	// short-circuiting on the first false or error. bound is always the
	// *S pointer this case's schema type was declared against.
	evaluate func(req *Request, bound any) (bool, error)

	// respond resolves this case's reply against the bound schema.
	respond func(bound any) (ResponseValue, error)
}

// operationDefinition is one compiled, frozen HTTP operation: one method,
// one pattern, one schema, and its ordered cases.
type operationDefinition struct {
	key            operationKey
	schema         any
	info           Operation
	cases          []caseDefinition
	middleware     []DeliveryMiddleware
	responseFields fieldPolicy
	fakerPolicies  []FakePolicy

	// newSchema and bind close over this operation's concrete schema type
	// S, captured once at the same compile step that produced this
	// operationDefinition. newSchema returns a fresh *S (as any) for gofi's
	// schema compiler; bind calls gofi.ValidateAndBind[S] against a live
	// request. Both are nil for operationDefinitions built directly in
	// tests that never register with gofi.
	newSchema func() any
	bind      func(c gofi.Context) (any, error)
}

// routeContext accumulates prefix/middleware while Routes values expand.
type routeContext struct {
	prefix     string
	middleware []DeliveryMiddleware
}

// methodContext is what a RouteMethod needs to compile: its fully joined,
// normalized pattern and the middleware inherited from enclosing groups.
type methodContext struct {
	pattern    string
	middleware []DeliveryMiddleware
}

// registry collects operationDefinitions while Routes values are applied,
// then validates, filters, and freezes them. It is mutable only during that
// construction phase; nothing after New/Mount begins compilation may add to
// or reorder it.
type registry struct {
	operations []operationDefinition
	errs       []error
}

func newRegistry() *registry {
	return &registry{}
}

func (r *registry) add(routes ...Routes) {
	ctx := routeContext{}
	for _, rt := range routes {
		if rt == nil {
			r.errs = append(r.errs, configFieldErr("routes", "a nil Routes value was passed"))
			continue
		}
		if err := rt.apply(r, ctx); err != nil {
			r.errs = append(r.errs, err)
		}
	}
}

// register is called by Route's apply once per compiled RouteMethod.
func (r *registry) register(def operationDefinition, err error) {
	if err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.operations = append(r.operations, def)
}

// freezeOptions carries the server-level knobs that affect freezing but
// belong to Config, not the registry itself.
type freezeOptions struct {
	basePath   string
	focus      []string
	production bool
}

type freezeReport struct {
	focusApplied bool
	focus        []string
	excludedOps  int
}

// FocusWarning is called once when Config.Focus filters the registry. Tests
// may override it; the default writes nothing so pure package tests stay
// quiet unless they opt in.
var FocusWarning = func(focus []string) {}

// freeze validates the accumulated operations, applies base-path joining,
// applies focus filtering, and returns the final immutable operation slice.
// It never mutates r.operations in place; callers get back a fresh slice
// safe for concurrent reads.
func (r *registry) freeze(opts freezeOptions) ([]operationDefinition, freezeReport, error) {
	var errs []error
	errs = append(errs, r.errs...)
	var report freezeReport

	ops := make([]operationDefinition, len(r.operations))
	copy(ops, r.operations)

	if opts.basePath != "" {
		for i := range ops {
			ops[i].key.pattern = joinPath(opts.basePath, ops[i].key.pattern)
		}
	}

	if err := validateNoDuplicateOperations(ops); err != nil {
		errs = append(errs, err)
	}
	if err := validateUniqueOperationIDs(ops); err != nil {
		errs = append(errs, err)
	}

	if len(opts.focus) > 0 {
		if opts.production {
			errs = append(errs, configFieldErr("focus", "Config.Focus must be empty in production mode"))
		} else {
			FocusWarning(opts.focus)
			report.focusApplied = true
			report.focus = cloneStrings(opts.focus)
			before := len(ops)
			ops = applyFocus(ops, opts.focus)
			report.excludedOps = before - len(ops)
		}
	}

	if len(errs) > 0 {
		return nil, report, errors.Join(errs...)
	}
	return ops, report, nil
}

func validateNoDuplicateOperations(ops []operationDefinition) error {
	seen := make(map[operationKey]bool, len(ops))
	var dupes []error
	for _, op := range ops {
		if seen[op.key] {
			dupes = append(dupes, configErr(op.key.method, op.key.pattern, "", "duplicate registration of this method and path"))
			continue
		}
		seen[op.key] = true
	}
	return errors.Join(dupes...)
}

func validateUniqueOperationIDs(ops []operationDefinition) error {
	seen := make(map[string]operationKey, len(ops))
	var dupes []error
	for _, op := range ops {
		if op.info.ID == "" {
			continue
		}
		if prior, ok := seen[op.info.ID]; ok {
			dupes = append(dupes, configErr(op.key.method, op.key.pattern, "",
				fmt.Sprintf("operation id %q is already used by %s %s", op.info.ID, prior.method, prior.pattern)))
			continue
		}
		seen[op.info.ID] = op.key
	}
	return errors.Join(dupes...)
}

func matchesFocus(focus []string, tags []string) bool {
	for _, f := range focus {
		for _, t := range tags {
			if f == t {
				return true
			}
		}
	}
	return false
}

// applyFocus keeps only operations/cases reachable under an any-match rule
// against Config.Focus. An operation whose own tags match focus is kept
// whole. Otherwise only its focus-matching cases are kept, plus a trailing
// Default (if it had one) so the filtered subset still has a safety net. An
// operation left with zero cases is dropped entirely rather than registered
// invalid and unnoticed.
func applyFocus(ops []operationDefinition, focus []string) []operationDefinition {
	out := make([]operationDefinition, 0, len(ops))
	for _, op := range ops {
		if matchesFocus(focus, op.info.Tags) {
			out = append(out, op)
			continue
		}

		var kept []caseDefinition
		var defaultCase *caseDefinition
		for i, c := range op.cases {
			if c.isDefault {
				defaultCase = &op.cases[i]
				continue
			}
			if matchesFocus(focus, c.tags) {
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			continue
		}
		if defaultCase != nil {
			kept = append(kept, *defaultCase)
		}
		op.cases = kept
		out = append(out, op)
	}
	return out
}

// joinPath joins two URL path segments with exactly one '/' between them.
// It is deliberately not filepath.Join/path.Clean: those collapse "." and
// ".." segments and could silently rewrite a meaningful route pattern.
func joinPath(a, b string) string {
	switch {
	case a == "" && b == "":
		return "/"
	case a == "":
		if !strings.HasPrefix(b, "/") {
			return "/" + b
		}
		return b
	case b == "":
		return a
	}
	aSlash := strings.HasSuffix(a, "/")
	bSlash := strings.HasPrefix(b, "/")
	switch {
	case aSlash && bSlash:
		return a + b[1:]
	case !aSlash && !bSlash:
		return a + "/" + b
	default:
		return a + b
	}
}

// normalizePattern canonicalizes a joined path into gofi's :name/*name
// syntax, accepting {name} as input sugar. It validates parameter/catch-all
// placement and naming; the canonical (colon/star) form is used everywhere
// afterward, including in errors and inspection.
func normalizePattern(pattern string) (string, error) {
	if pattern == "" {
		pattern = "/"
	}
	if !strings.HasPrefix(pattern, "/") {
		pattern = "/" + pattern
	}

	segments := strings.Split(pattern, "/")
	seenParams := map[string]bool{}
	for i, seg := range segments {
		if seg == "" {
			continue
		}

		switch seg[0] {
		case '{':
			if !strings.HasSuffix(seg, "}") || len(seg) < 3 {
				return "", configFieldErr("pattern", fmt.Sprintf("malformed parameter segment %q in %q", seg, pattern))
			}
			name := seg[1 : len(seg)-1]
			if name == "" {
				return "", configFieldErr("pattern", fmt.Sprintf("empty parameter name in %q", pattern))
			}
			if seenParams[name] {
				return "", configFieldErr("pattern", fmt.Sprintf("duplicate parameter name %q in %q", name, pattern))
			}
			seenParams[name] = true
			segments[i] = ":" + name

		case ':':
			name := seg[1:]
			if name == "" {
				return "", configFieldErr("pattern", fmt.Sprintf("empty parameter name in %q", pattern))
			}
			if seenParams[name] {
				return "", configFieldErr("pattern", fmt.Sprintf("duplicate parameter name %q in %q", name, pattern))
			}
			seenParams[name] = true

		case '*':
			name := seg[1:]
			if name == "" {
				return "", configFieldErr("pattern", fmt.Sprintf("empty catch-all name in %q", pattern))
			}
			if i != len(segments)-1 {
				return "", configFieldErr("pattern", fmt.Sprintf("catch-all %q must be the last segment in %q", seg, pattern))
			}
		}
	}

	return strings.Join(segments, "/"), nil
}
