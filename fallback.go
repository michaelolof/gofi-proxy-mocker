package mock

import (
	"encoding/json"

	"github.com/michaelolof/gofi"
)

// Fallback serves a request that matched no case: an unknown route, a
// registered route whose method-miss reaches it, or a registered route
// whose cases all missed. It never runs for a matched case.
type Fallback interface {
	Serve(req *Request, c gofi.Context) error
}

// FallbackFunc adapts a plain function to Fallback.
type FallbackFunc func(req *Request, c gofi.Context) error

func (f FallbackFunc) Serve(req *Request, c gofi.Context) error { return f(req, c) }

// NotFound returns a Fallback that answers every miss with a local 404 and
// the given body, without any network forwarding. It is the safe default:
// a mock server that starts without a configured Fallback never dials out.
//
// It writes body directly as JSON rather than going through gofi's
// schema-validated c.Send: a fallback can run for a completely unknown
// route (no schema registered at all) or for a registered route whose
// declared responses don't happen to include a 404 shaped like body, so
// there is no schema to validate against in general.
func NotFound(body any) Fallback {
	return FallbackFunc(func(req *Request, c gofi.Context) error {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		c.Writer().Header().Set("Content-Type", "application/json")
		return c.SendBytes(404, encoded)
	})
}

// CustomFallback wraps fn as a Fallback, for miss handling that isn't a
// plain local 404 or a proxy.
func CustomFallback(fn FallbackFunc) Fallback {
	return fn
}

func defaultFallback() Fallback {
	return NotFound(map[string]any{"error": "no mock matched this request"})
}
