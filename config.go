package mock

import (
	"net/http"
	"strings"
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

	// Middleware observes or mutates every matched response before final
	// delivery, in declaration order.
	Middleware []DeliveryMiddleware

	// ResponseFields configures request-header-driven patching of selected
	// response Body fields. Disabled by default.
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
}
