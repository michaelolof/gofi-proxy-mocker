package mock

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/michaelolof/gofi"
	"github.com/valyala/fasthttp"
)

// ProxyOption configures a Proxy fallback.
type ProxyOption func(*proxyConfig)

type proxyConfig struct {
	timeout      time.Duration
	preserveHost bool
}

// WithProxyTimeout bounds how long the proxy waits for the upstream,
// independent of the incoming request's own deadline (the tighter of the
// two always wins). Defaults to 30s.
func WithProxyTimeout(d time.Duration) ProxyOption {
	return func(c *proxyConfig) { c.timeout = d }
}

// WithProxyHostPreserved forwards the original inbound Host header instead
// of replacing it with the upstream's host (the default).
func WithProxyHostPreserved() ProxyOption {
	return func(c *proxyConfig) { c.preserveHost = true }
}

// Proxy returns a Fallback that faithfully forwards every unmatched
// ordinary HTTP request to one real upstream and returns its response
// unchanged: method, path, raw query, body, and end-to-end headers in both
// directions, minus hop-by-hop headers.
//
// target is validated immediately — it must parse as an absolute http(s)
// URL with a host and no userinfo/query/fragment of its own — because a
// proxy target is normally a fixed configuration value, not user input.
// Proxy panics on an invalid target rather than returning an error, the
// same way regexp.MustCompile does for a fixed pattern.
func Proxy(target string, options ...ProxyOption) Fallback {
	u := mustParseProxyTarget(target)

	cfg := proxyConfig{timeout: 30 * time.Second}
	for _, o := range options {
		o(&cfg)
	}

	isTLS := u.Scheme == "https"
	addr := u.Host
	if !strings.Contains(addr, ":") {
		if isTLS {
			addr += ":443"
		} else {
			addr += ":80"
		}
	}

	return &proxyFallback{
		target: u,
		client: &fasthttp.HostClient{Addr: addr, IsTLS: isTLS},
		cfg:    cfg,
	}
}

func mustParseProxyTarget(target string) *url.URL {
	u, err := url.Parse(target)
	if err != nil {
		panic(fmt.Sprintf("mock: invalid proxy target %q: %v", target, err))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		panic(fmt.Sprintf("mock: invalid proxy target %q: scheme must be http or https", target))
	}
	if u.Host == "" {
		panic(fmt.Sprintf("mock: invalid proxy target %q: missing host", target))
	}
	if u.User != nil {
		panic(fmt.Sprintf("mock: invalid proxy target %q: userinfo is not supported", target))
	}
	if u.RawQuery != "" || u.Fragment != "" {
		panic(fmt.Sprintf("mock: invalid proxy target %q: a query or fragment on the target is not supported", target))
	}
	return u
}

type proxyFallback struct {
	target *url.URL
	client *fasthttp.HostClient
	cfg    proxyConfig
}

func (p *proxyFallback) Serve(req *Request, c gofi.Context) error {
	fctx := c.Request().FastHTTPContext()

	outReq := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(outReq)

	fctx.Request.Header.CopyTo(&outReq.Header)
	stripHopByHopRequestHeaders(&outReq.Header)

	// The request URI passed to a HostClient must stay relative (path plus
	// query only): setting an absolute URI here silently overrides whatever
	// Host is set below when fasthttp writes the request, since HostClient
	// always dials its own Addr regardless of the URI's host.
	outReq.SetRequestURI(p.relativeTargetURI(fctx))
	outReq.Header.SetMethod(req.Method)
	if p.cfg.preserveHost {
		outReq.Header.SetHost(string(fctx.Host()))
	} else {
		outReq.Header.SetHost(p.target.Host)
	}
	outReq.SetBody(fctx.PostBody())

	outResp := fasthttp.AcquireResponse()
	defer fasthttp.ReleaseResponse(outResp)

	deadline := time.Now().Add(p.cfg.timeout)
	if reqDeadline, ok := req.Context.Deadline(); ok && reqDeadline.Before(deadline) {
		deadline = reqDeadline
	}

	if err := p.client.DoDeadline(outReq, outResp, deadline); err != nil {
		return p.sendBadGateway(c, err)
	}

	stripHopByHopResponseHeaders(&outResp.Header)
	outResp.Header.VisitAll(func(k, v []byte) {
		c.Writer().Header().Add(string(k), string(v))
	})

	return c.SendBytes(outResp.StatusCode(), append([]byte(nil), outResp.Body()...))
}

// relativeTargetURI builds the outbound request URI from the target's base
// path plus the inbound request's original (still-escaped) path and raw
// query string, so proxying never silently re-encodes either. It stays
// relative (no scheme/host) — see the comment at its call site for why.
func (p *proxyFallback) relativeTargetURI(fctx *fasthttp.RequestCtx) string {
	uri := joinPath(p.target.Path, string(fctx.URI().PathOriginal()))
	if qs := fctx.URI().QueryString(); len(qs) > 0 {
		uri += "?" + string(qs)
	}
	return uri
}

// ProxyFailure is called whenever a Proxy fallback's upstream request
// fails (dial, TLS, timeout, or disconnect), before the client-facing 502
// is written. The client response never includes cause's details — no
// host, port, or TLS internals — so this hook is where that information
// stays available for logging/observability. Defaults to a no-op.
var ProxyFailure = func(target string, cause error) {}

// sendBadGateway maps any dial/TLS/timeout/upstream-disconnect failure to a
// stable 502 without leaking network details into the client response. It
// always returns nil after a successful write: once the 502 owns the
// response, nothing may attempt a second write over it (in particular,
// returning the original error here would let gofi's default error
// handler try to write its own JSON error body on top of ours).
func (p *proxyFallback) sendBadGateway(c gofi.Context, cause error) error {
	ProxyFailure(p.target.String(), cause)
	if err := c.SendString(502, "bad gateway"); err != nil {
		return err
	}
	return nil
}

var hopByHopHeaders = map[string]struct{}{
	"Connection":          {},
	"Keep-Alive":          {},
	"Proxy-Authenticate":  {},
	"Proxy-Authorization": {},
	"Te":                  {},
	"Trailer":             {},
	"Transfer-Encoding":   {},
	"Upgrade":             {},
}

func stripHopByHopRequestHeaders(h *fasthttp.RequestHeader) {
	remove := hopByHopKeysToRemove(string(h.Peek("Connection")))
	h.VisitAll(func(k, _ []byte) {
		if isHopByHop(string(k), remove) {
			remove[string(k)] = struct{}{}
		}
	})
	for k := range remove {
		h.Del(k)
	}
}

func stripHopByHopResponseHeaders(h *fasthttp.ResponseHeader) {
	remove := hopByHopKeysToRemove(string(h.Peek("Connection")))
	h.VisitAll(func(k, _ []byte) {
		if isHopByHop(string(k), remove) {
			remove[string(k)] = struct{}{}
		}
	})
	for k := range remove {
		h.Del(k)
	}
}

// hopByHopKeysToRemove seeds the removal set with the fixed hop-by-hop list
// plus every header named as a Connection token (e.g. "Connection: X-Foo"
// also removes X-Foo).
func hopByHopKeysToRemove(connectionValue string) map[string]struct{} {
	set := make(map[string]struct{}, len(hopByHopHeaders)+2)
	for k := range hopByHopHeaders {
		set[k] = struct{}{}
	}
	for _, tok := range strings.Split(connectionValue, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		set[fasthttpCanonicalHeaderKey(tok)] = struct{}{}
	}
	return set
}

func isHopByHop(key string, remove map[string]struct{}) bool {
	_, ok := remove[fasthttpCanonicalHeaderKey(key)]
	return ok
}

// fasthttpCanonicalHeaderKey mirrors http.CanonicalHeaderKey without
// depending on net/textproto's exact behavior for non-ASCII input; it only
// needs to agree with itself, since both sides of every comparison here go
// through it.
func fasthttpCanonicalHeaderKey(key string) string {
	b := []byte(strings.ToLower(key))
	upperNext := true
	for i, c := range b {
		if upperNext && c >= 'a' && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
		upperNext = c == '-'
	}
	return string(b)
}
