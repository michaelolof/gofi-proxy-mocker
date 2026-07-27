package mock

import (
	"fmt"
	"sync/atomic"
)

// ConfigurationError describes one invalid piece of route/case declaration
// found while building the registry. Configuration errors are accumulated
// and returned together rather than failing on the first one, so a user can
// fix every problem in one pass instead of one at a time.
type ConfigurationError struct {
	Method  string
	Pattern string
	Case    string
	Field   string
	Message string
}

func (e *ConfigurationError) Error() string {
	switch {
	case e.Method != "" && e.Pattern != "" && e.Case != "":
		return fmt.Sprintf("%s %s: case %q: %s", e.Method, e.Pattern, e.Case, e.Message)
	case e.Method != "" && e.Pattern != "":
		return fmt.Sprintf("%s %s: %s", e.Method, e.Pattern, e.Message)
	case e.Field != "":
		return fmt.Sprintf("%s: %s", e.Field, e.Message)
	default:
		return e.Message
	}
}

func configErr(method, pattern, caseName, message string) error {
	return &ConfigurationError{Method: method, Pattern: pattern, Case: caseName, Message: message}
}

func configFieldErr(field, message string) error {
	return &ConfigurationError{Field: field, Message: message}
}

// ErrorKind classifies runtime and configuration-adjacent failures.
type ErrorKind string

const (
	// ErrorConfiguration identifies startup/configuration failures.
	ErrorConfiguration ErrorKind = "configuration"
	// ErrorValidation identifies request schema validation failures.
	ErrorValidation ErrorKind = "request_validation"
	// ErrorPredicate identifies predicate callback failures.
	ErrorPredicate ErrorKind = "predicate"
	// ErrorReply identifies reply callback failures.
	ErrorReply ErrorKind = "reply"
	// ErrorFaker identifies faker generation failures.
	ErrorFaker ErrorKind = "faker"
	// ErrorFieldOverride identifies response-field patch failures.
	ErrorFieldOverride ErrorKind = "response_fields"
	// ErrorMiddleware identifies delivery middleware failures.
	ErrorMiddleware ErrorKind = "middleware"
	// ErrorUpstream identifies proxy/upstream failures.
	ErrorUpstream ErrorKind = "upstream"
)

// RuntimeError carries stable operation/case identity for a request-time
// failure.
type RuntimeError struct {
	Kind      ErrorKind
	Operation OperationMatch
	Case      CaseMatch
	Err       error
}

func (e *RuntimeError) Error() string {
	switch {
	case e == nil:
		return "<nil>"
	case e.Operation.Method != "" && e.Operation.Pattern != "" && e.Case.Name != "":
		return fmt.Sprintf("%s %s: case %q (%s): %v", e.Operation.Method, e.Operation.Pattern, e.Case.Name, e.Kind, e.Err)
	case e.Operation.Method != "" && e.Operation.Pattern != "":
		return fmt.Sprintf("%s %s (%s): %v", e.Operation.Method, e.Operation.Pattern, e.Kind, e.Err)
	default:
		return fmt.Sprintf("%s: %v", e.Kind, e.Err)
	}
}

func (e *RuntimeError) Unwrap() error { return e.Err }

func newRuntimeError(kind ErrorKind, op OperationMatch, c CaseMatch, err error) *RuntimeError {
	if err == nil {
		return nil
	}
	if existing, ok := err.(*RuntimeError); ok {
		if existing.Kind == "" {
			existing.Kind = kind
		}
		if existing.Operation.Method == "" {
			existing.Operation = op
		}
		if existing.Case.Name == "" {
			existing.Case = c
		}
		return existing
	}
	return &RuntimeError{Kind: kind, Operation: op, Case: c, Err: err}
}

// Hooks receives optional startup and runtime observability callbacks.
type Hooks struct {
	Warning  func(string)
	Decision func(DecisionEvent)
	Error    func(*RuntimeError)
}

// DecisionKind identifies a non-error runtime routing/delivery decision.
type DecisionKind string

const (
	// DecisionMatch reports a matched operation/case.
	DecisionMatch DecisionKind = "match"
	// DecisionFallback reports a fallback selection.
	DecisionFallback DecisionKind = "fallback"
	// DecisionBehavior reports a built-in behavior taking effect.
	DecisionBehavior DecisionKind = "behavior"
)

// DecisionEvent describes one routing or behavior decision.
type DecisionEvent struct {
	Kind      DecisionKind
	Request   DecisionRequest
	Operation OperationMatch
	Case      CaseMatch
	Detail    string
}

// DecisionRequest is the request identity attached to a DecisionEvent.
type DecisionRequest struct {
	Method string
	Path   string
}

type hooksRuntime struct {
	warning  atomic.Pointer[func(string)]
	decision atomic.Pointer[func(DecisionEvent)]
	err      atomic.Pointer[func(*RuntimeError)]
}

func newHooksRuntime(h Hooks) *hooksRuntime {
	rt := &hooksRuntime{}
	if h.Warning != nil {
		fn := h.Warning
		rt.warning.Store(&fn)
	}
	if h.Decision != nil {
		fn := h.Decision
		rt.decision.Store(&fn)
	}
	if h.Error != nil {
		fn := h.Error
		rt.err.Store(&fn)
	}
	return rt
}

func (h *hooksRuntime) warn(message string) {
	if h == nil {
		return
	}
	if fn := h.warning.Load(); fn != nil && *fn != nil {
		callHook(func() { (*fn)(message) })
	}
}

func (h *hooksRuntime) decide(event DecisionEvent) {
	if h == nil {
		return
	}
	if fn := h.decision.Load(); fn != nil && *fn != nil {
		callHook(func() { (*fn)(event) })
	}
}

func (h *hooksRuntime) report(err *RuntimeError) {
	if h == nil || err == nil {
		return
	}
	if fn := h.err.Load(); fn != nil && *fn != nil {
		callHook(func() { (*fn)(err) })
	}
}

func callHook(fn func()) {
	defer func() { _ = recover() }()
	fn()
}
