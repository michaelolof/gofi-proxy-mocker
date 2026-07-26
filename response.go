package mock

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/michaelolof/gofi-proxy-mocker/internal/reflectutil"
)

// ResponseValue is a fully resolved reply: status, response body value,
// headers, and delay. ReplyResponse builds one directly; Reply/ReplyFunc
// build one implicitly, merging in the case's static Headers/Delay.
type ResponseValue struct {
	Status  int
	Value   any
	Headers http.Header
	Delay   time.Duration
}

type resolutionKind uint8

const (
	resolutionMiss resolutionKind = iota
	resolutionMatch
)

// OperationMatch identifies the operation a resolved/missed request belongs
// to, for delivery middleware and inspection.
type OperationMatch struct {
	Method  string
	Pattern string
	ID      string
	Tags    []string
}

// CaseMatch identifies the specific case that matched.
type CaseMatch struct {
	Name string
	Tags []string
}

// resolvedCase is the pure resolver's result. kind distinguishes a real
// match (even one whose Value is nil) from a miss; the two must never be
// confused by callers.
type resolvedCase struct {
	kind       resolutionKind
	operation  OperationMatch
	caseMatch  CaseMatch
	response   ResponseValue
	fields     fieldPolicy
	fieldInput map[string]any

	// fakerPolicies is the matched case's Fake(...) policy, or the
	// operation's if the case set none. Empty means neither declared one;
	// the caller (which knows the server-level default, if any) decides
	// what that means.
	fakerPolicies []FakePolicy
}

// resolveOperation walks def's cases in frozen declaration order against
// the raw request snapshot and the bound schema pointer (as any; each
// case's evaluate/respond closures close over the concrete type they were
// declared against). It returns immediately on the first full match: later
// predicates and responders never run. A predicate or reply error stops
// resolution outright, wrapped with operation/case identity. Every match's
// response value is deep-cloned so no two callers can ever observe or
// mutate the same underlying data.
func resolveOperation(def *operationDefinition, req *Request, bound any) (resolvedCase, error) {
	for _, c := range def.cases {
		matched, err := c.evaluate(req, bound)
		if err != nil {
			return resolvedCase{}, wrapCaseError(def.key, c.name, err)
		}
		if !matched {
			continue
		}

		rv, err := c.respond(bound)
		if err != nil {
			return resolvedCase{}, wrapCaseError(def.key, c.name, err)
		}
		rv.Value = reflectutil.Clone(rv.Value)

		fakerPolicies := c.fakerPolicies
		if len(fakerPolicies) == 0 {
			fakerPolicies = def.fakerPolicies
		}

		fields := effectiveFieldPolicy(def.responseFields, fieldPolicyFromPaths(c.responseFields))

		return resolvedCase{
			kind:          resolutionMatch,
			operation:     OperationMatch{Method: def.key.method, Pattern: def.key.pattern, ID: def.info.ID, Tags: def.info.Tags},
			caseMatch:     CaseMatch{Name: c.name, Tags: c.tags},
			response:      rv,
			fields:        fields,
			fakerPolicies: fakerPolicies,
		}, nil
	}
	return resolvedCase{kind: resolutionMiss}, nil
}

func wrapCaseError(key operationKey, caseName string, err error) error {
	return fmt.Errorf("%s %s: case %q: %w", key.method, key.pattern, caseName, err)
}

// waitDelay blocks for d, or until ctx is done, whichever comes first. The
// resolver itself never sleeps — Delay is carried as data on ResponseValue
// so delivery middleware gets a chance to replace it before this runs.
// Returning ctx.Err() on cancellation means a client disconnect or shutdown
// during the wait is reported rather than silently finishing the sleep.
func waitDelay(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
