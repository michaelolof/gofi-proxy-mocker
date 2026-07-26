package mock

import (
	"context"
	"net/http"
	"net/url"

	"github.com/michaelolof/gofi"
)

// Request is an immutable snapshot of the raw incoming request. It exists
// for predicates and scenarios that fall outside the bound schema:
// repeated query/header values, raw bytes, or unusual content types. The
// library captures one snapshot per request; it owns independent copies of
// every byte slice and multi-value collection, so it remains safe to read
// even from a delayed response after the live request has advanced.
//
// Context is the request's context at the moment of capture. On a live
// request it carries cancellation for client disconnect/shutdown; callers
// that hold a Request past the handler returning (e.g. inside a delayed
// reply) should still treat it as read-only request data, not as a
// long-lived context source.
type Request struct {
	Context context.Context
	Method  string
	Path    string
	Query   url.Values
	Headers http.Header
	Cookies []*http.Cookie
	Body    []byte
}

// newRequestSnapshot captures a Request from a live gofi.Context. It reads
// through the underlying fasthttp request because gofi.Context's own
// convenience accessors (Query, HeaderVal) return only the first value for
// a repeated key; the raw fasthttp request preserves every occurrence.
func newRequestSnapshot(c gofi.Context) *Request {
	fctx := c.Request().FastHTTPContext()

	query := make(url.Values)
	fctx.QueryArgs().VisitAll(func(k, v []byte) {
		query.Add(string(k), string(v))
	})

	headers := make(http.Header)
	fctx.Request.Header.VisitAll(func(k, v []byte) {
		headers.Add(string(k), string(v))
	})

	var cookies []*http.Cookie
	for name, value := range fctx.Request.Header.Cookies() {
		cookies = append(cookies, &http.Cookie{Name: string(name), Value: string(value)})
	}

	return &Request{
		Context: c.Context(),
		Method:  c.Method(),
		Path:    c.Path(),
		Query:   query,
		Headers: headers,
		Cookies: cookies,
		Body:    append([]byte(nil), fctx.PostBody()...),
	}
}
