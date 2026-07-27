package mock

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// ValidationErrorPolicy controls what happens when gofi's own schema
// binding/validation fails for a matched route.
type ValidationErrorPolicy int

const (
	// ValidationErrorReturn returns gofi's validation error as-is: the
	// safe default. A malformed request never silently reaches fallback.
	ValidationErrorReturn ValidationErrorPolicy = iota

	// ValidationErrorFallback treats a request validation failure (bad or
	// missing client input, not a programming/configuration error) as a
	// mock miss and hands it to the configured Fallback. Meant for partial
	// mocking, where "the request doesn't look like what this operation
	// expects" should proxy through rather than fail locally.
	ValidationErrorFallback
)

// ResponseFields configures request-header-driven patching of selected
// response body fields for interactive local testing.
type ResponseFields struct {
	Enabled  bool
	Header   string
	MaxBytes int
}

// Behaviors configures built-in request-header-triggered fault behaviors
// for one matched path prefix.
type Behaviors struct {
	Failure *SyntheticFailure
	Delay   *DelayBehavior
	Timeout *TimeoutBehavior
	Reset   *ResetBehavior
	Flaky   *FlakyBehavior
	Retry   *RetryBehavior
}

// SyntheticFailure is the status/header/body payload a behavior may return
// instead of continuing to normal mock delivery.
type SyntheticFailure struct {
	Status  int
	Headers http.Header
	Value   any
}

// DelayBehavior configures the delay behavior's default and upper bound.
type DelayBehavior struct {
	Default time.Duration
	Max     time.Duration
}

// TimeoutMode selects how timeout behavior ends the connection.
type TimeoutMode string

const (
	// TimeoutHang keeps the connection open without a response until the
	// client gives up or the server shuts down.
	TimeoutHang TimeoutMode = "hang"
	// TimeoutClose closes the connection after the configured timeout.
	TimeoutClose TimeoutMode = "close"
)

// TimeoutBehavior configures connection hang/close behavior after a delay.
type TimeoutBehavior struct {
	Mode  TimeoutMode
	After time.Duration
}

// ResetBehavior enables connection-reset behavior for the matched prefix.
type ResetBehavior struct{}

// RandomSource supplies randomness for FlakyBehavior. A custom source makes
// tests deterministic.
type RandomSource interface {
	Float64() float64
}

// FlakyBehavior fails a percentage of requests before normal mock delivery.
type FlakyBehavior struct {
	Rate    float64
	Failure *SyntheticFailure
	Random  RandomSource
}

// RetryBehavior fails the first Count attempts, then allows normal mock
// delivery for that retry key.
type RetryBehavior struct {
	Count   int
	Failure *SyntheticFailure
}

const (
	defaultResponseFieldsHeader   = "X-Mock-Fields"
	defaultResponseFieldsMaxBytes = 8 << 10
)

func normalizeResponseFieldsConfig(cfg ResponseFields) (ResponseFields, error) {
	header := strings.TrimSpace(cfg.Header)
	if header == "" {
		header = defaultResponseFieldsHeader
	}
	cfg.Header = http.CanonicalHeaderKey(header)
	if cfg.Header == "" {
		return cfg, configFieldErr("responseFields", "header name must not be empty")
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultResponseFieldsMaxBytes
	}
	return cfg, nil
}

// Config configures a standalone server or an advanced Mount.
type Config struct {
	// Address is the bind address for Listen (e.g. ":4000"). Start ignores
	// it and always binds an ephemeral port unless Address specifies one.
	Address string

	// BasePath is joined in front of every route pattern.
	BasePath string

	// Fallback serves any request that matches no case. Defaults to a safe
	// local 404 that never dials out.
	Fallback Fallback

	// Docs configures OpenAPI/documentation serving. Disabled by default.
	Docs Docs

	// Behaviors configures built-in header-driven fault behaviors by request
	// path prefix. A nil/empty map disables them entirely. Like response
	// fields, these controls are meant for trusted local/test traffic rather
	// than arbitrary public clients.
	Behaviors map[string]Behaviors

	// BehaviorHeader names the control header for built-in fault behaviors.
	// Empty defaults to X-Mock-Behavior.
	BehaviorHeader string

	// BehaviorSessionHeader optionally scopes retry state by a request header.
	BehaviorSessionHeader string

	// Middleware observes or mutates every matched response before final
	// delivery, in declaration order.
	Middleware []DeliveryMiddleware

	// ResponseFields configures request-header-driven patching of selected
	// response Body fields. Disabled by default. This is intended for
	// trusted local/test traffic rather than arbitrary public clients.
	ResponseFields ResponseFields

	// Faker is the server-level fake-data default, used only for an
	// operation/case that declared no Fake(...) policy of its own.
	// Disabled by default.
	Faker FakerConfig

	// Focus, if non-empty, compiles only cases/operations whose tags
	// intersect it. Rejected in production mode.
	Focus []string

	// Production rejects unsafe, request-controlled development features
	// (starting with a non-empty Focus) with an accumulated error.
	Production bool

	// ValidationErrors selects what happens when gofi's schema validation
	// fails for a matched route.
	ValidationErrors ValidationErrorPolicy

	// Hooks receives optional warning/decision/error callbacks for startup
	// and runtime observability. Nil hooks are ignored.
	Hooks Hooks
}

func normalizeBehaviorHeader(header string) (string, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		header = defaultBehaviorHeader
	}
	header = http.CanonicalHeaderKey(header)
	if header == "" {
		return "", configFieldErr("behaviorHeader", "header name must not be empty")
	}
	return header, nil
}

func normalizeBehaviorSessionHeader(header string) (string, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", nil
	}
	header = http.CanonicalHeaderKey(header)
	if header == "" {
		return "", configFieldErr("behaviorSessionHeader", "header name must not be empty")
	}
	return header, nil
}

func validateSyntheticFailure(field string, failure *SyntheticFailure) error {
	if failure == nil {
		return nil
	}
	if failure.Status != 0 && (failure.Status < 100 || failure.Status > 599) {
		return configFieldErr(field, "status must be a valid HTTP status code (100-599)")
	}
	if err := validateHeaderNames(failure.Headers); err != nil {
		return configFieldErr(field, err.Error())
	}
	return nil
}

func validateFiniteRate(field string, rate float64) error {
	if math.IsNaN(rate) || math.IsInf(rate, 0) {
		return configFieldErr(field, "rate must be finite")
	}
	if rate < 0 || rate > 1 {
		return configFieldErr(field, fmt.Sprintf("rate %.4g must be between 0 and 1", rate))
	}
	return nil
}
