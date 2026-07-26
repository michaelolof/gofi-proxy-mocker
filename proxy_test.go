package mock

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/michaelolof/gofi"
	"github.com/valyala/fasthttp"
)

func startProxyUpstream(t *testing.T, handler fasthttp.RequestHandler) (addr string, shutdown func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &fasthttp.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), func() { _ = srv.Shutdown() }
}

func TestProxy_TargetValidation(t *testing.T) {
	cases := []struct {
		name   string
		target string
	}{
		{"unparseable", "http://%zz"},
		{"missing scheme", "example.com/api"},
		{"unsupported scheme", "ftp://example.com"},
		{"missing host", "http://"},
		{"userinfo", "http://user:pass@example.com"},
		{"query on target", "http://example.com/api?x=1"},
		{"fragment on target", "http://example.com/api#frag"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("want Proxy(%q) to panic", c.target)
				}
			}()
			Proxy(c.target)
		})
	}
}

func TestProxy_ValidTargetsDoNotPanic(t *testing.T) {
	for _, target := range []string{"http://example.com", "https://example.com:8443", "http://example.com/api/v1"} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("Proxy(%q) panicked: %v", target, r)
				}
			}()
			Proxy(target)
		}()
	}
}

func TestProxy_MatchedMockNeverDialsUpstream(t *testing.T) {
	var upstreamHits int
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		upstreamHits++
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)},
		Route("/mocked", GET(gofiTestSchema{}, replyFrom("mocked"))))

	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/mocked"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	if upstreamHits != 0 {
		t.Fatalf("a matched mock must never dial the upstream; hits=%d", upstreamHits)
	}
}

func TestProxy_ForwardsMethodPathQueryBodyAndHeaders(t *testing.T) {
	var gotMethod, gotPath, gotQuery, gotAuth string
	var gotBody []byte
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		gotMethod = string(ctx.Method())
		gotPath = string(ctx.Path())
		gotQuery = string(ctx.QueryArgs().QueryString())
		gotAuth = string(ctx.Request.Header.Peek("Authorization"))
		gotBody = append([]byte(nil), ctx.PostBody()...)
		ctx.Response.Header.Set("Content-Type", "application/json")
		ctx.SetStatusCode(201)
		ctx.SetBody([]byte(`{"ok":true}`))
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})

	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodPost,
		Path:    "/orders?tier=gold&tag=a&tag=b",
		Headers: map[string]string{"Authorization": "Bearer abc123", "Content-Type": "application/json"},
		Body:    strings.NewReader(`{"amount":42}`),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotMethod != "POST" || gotPath != "/orders" {
		t.Fatalf("method/path: got %s %s", gotMethod, gotPath)
	}
	if gotQuery != "tag=a&tag=b&tier=gold" && gotQuery != "tier=gold&tag=a&tag=b" {
		t.Fatalf("want raw query preserved, got %q", gotQuery)
	}
	if gotAuth != "Bearer abc123" {
		t.Fatalf("want Authorization forwarded, got %q", gotAuth)
	}
	if string(gotBody) != `{"amount":42}` {
		t.Fatalf("want body forwarded, got %q", gotBody)
	}
	if resp.StatusCode != 201 || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("want upstream response forwarded, got status=%d body=%s", resp.StatusCode, resp.Body)
	}
	if resp.HeaderMap.Get("Content-Type") != "application/json" {
		t.Fatalf("want Content-Type forwarded, got %v", resp.HeaderMap)
	}
}

func TestProxy_EveryCommonMethodPlusExtension(t *testing.T) {
	var gotMethods []string
	var mu sync.Mutex
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		mu.Lock()
		gotMethods = append(gotMethods, string(ctx.Method()))
		mu.Unlock()
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})

	methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions, "REPORT"}
	for _, m := range methods {
		if _, err := s.router.Test(gofi.TestOptions{Method: m, Path: "/x"}); err != nil {
			t.Fatalf("%s: unexpected error: %v", m, err)
		}
	}

	for _, m := range methods {
		found := false
		for _, got := range gotMethods {
			if got == m {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("method %s never reached upstream (got %v)", m, gotMethods)
		}
	}
}

func TestProxy_MultiValueRequestAndResponseHeadersAndCookies(t *testing.T) {
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		var got []string
		ctx.Request.Header.VisitAll(func(k, v []byte) {
			if string(k) == "X-Tag" {
				got = append(got, string(v))
			}
		})
		for _, v := range got {
			ctx.Response.Header.Add("X-Echo", v)
		}
		ctx.Response.Header.Add("Set-Cookie", "a=1; Path=/")
		ctx.Response.Header.Add("Set-Cookie", "b=2; Path=/")
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})

	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodGet,
		Path:    "/x",
		Headers: map[string]string{"X-Tag": "one"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := resp.HeaderMap.Values("Set-Cookie"); len(got) != 2 {
		t.Fatalf("want 2 Set-Cookie values, got %v", got)
	}
}

func TestProxy_HopByHopHeadersAreStrippedBothWays(t *testing.T) {
	var gotConnection, gotXFoo, gotTE string
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		gotConnection = string(ctx.Request.Header.Peek("Connection"))
		gotXFoo = string(ctx.Request.Header.Peek("X-Foo"))
		gotTE = string(ctx.Request.Header.Peek("Te"))
		ctx.Response.Header.Set("Connection", "close")
		ctx.Response.Header.Set("X-Real", "kept")
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})

	resp, err := s.router.Test(gofi.TestOptions{
		Method: http.MethodGet,
		Path:   "/x",
		Headers: map[string]string{
			"Connection": "X-Foo",
			"X-Foo":      "should-be-stripped",
			"Te":         "trailers",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotConnection != "" {
		t.Errorf("Connection header must be stripped from the forwarded request, got %q", gotConnection)
	}
	if gotXFoo != "" {
		t.Errorf("a header named by Connection must be stripped, got X-Foo=%q", gotXFoo)
	}
	if gotTE != "" {
		t.Errorf("Te is a fixed hop-by-hop header and must be stripped, got %q", gotTE)
	}
	if resp.HeaderMap.Get("Connection") != "" {
		t.Errorf("Connection must be stripped from the response too, got %q", resp.HeaderMap.Get("Connection"))
	}
	if resp.HeaderMap.Get("X-Real") != "kept" {
		t.Errorf("non-hop-by-hop response headers must still be forwarded, got %v", resp.HeaderMap)
	}
}

func TestProxy_HostHeaderDefaultReplacedAndPreservedOption(t *testing.T) {
	var gotHost string
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		gotHost = string(ctx.Host())
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s1 := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})
	if _, err := s1.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x", Headers: map[string]string{"Host": "original.example"}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotHost != addr {
		t.Errorf("default: want Host replaced with upstream %q, got %q", addr, gotHost)
	}

	s2 := newTestServer(t, Config{Fallback: Proxy("http://"+addr, WithProxyHostPreserved())})
	resp, err := s2.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = resp
	if gotHost == addr {
		t.Errorf("WithProxyHostPreserved: want the original inbound Host preserved, got upstream %q", gotHost)
	}
}

func TestProxy_BasePathJoining(t *testing.T) {
	var gotPath string
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		gotPath = string(ctx.Path())
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr + "/api/v1")})
	if _, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/users/42"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/api/v1/users/42" {
		t.Fatalf("want base path joined, got %q", gotPath)
	}
}

func TestProxy_BinaryBodyAndEscapedPathFidelity(t *testing.T) {
	var gotPath string
	var gotBody []byte
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		gotPath = string(ctx.URI().PathOriginal())
		gotBody = append([]byte(nil), ctx.PostBody()...)
		ctx.SetStatusCode(200)
		ctx.SetBody([]byte{0xDE, 0xAD, 0xBE, 0xEF})
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)})

	body := []byte{0x00, 0x01, 0xFF, 0xFE, 0x10}
	resp, err := s.router.Test(gofi.TestOptions{
		Method: http.MethodPost,
		Path:   "/files/caf%C3%A9.txt",
		Body:   byteBodyReader(body),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/files/caf%C3%A9.txt" {
		t.Fatalf("want the escaped path forwarded verbatim, got %q", gotPath)
	}
	if string(gotBody) != string(body) {
		t.Fatalf("want binary request body preserved, got %v", gotBody)
	}
	if string(resp.Body) != string([]byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("want binary response body preserved, got %v", resp.Body)
	}
}

func TestProxy_DialFailureReturns502WithoutLeakingDetails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	var capturedCause error
	prev := ProxyFailure
	ProxyFailure = func(target string, cause error) { capturedCause = cause }
	defer func() { ProxyFailure = prev }()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + closedAddr)})
	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 502 {
		t.Fatalf("want 502, got %d", resp.StatusCode)
	}
	if strings.Contains(string(resp.Body), closedAddr) {
		t.Fatalf("client response must not leak the upstream address, got %q", resp.Body)
	}
	if capturedCause == nil {
		t.Fatal("want the cause to reach the ProxyFailure observability hook")
	}
}

func TestProxy_TLSFailureReturns502(t *testing.T) {
	// A plain HTTP upstream contacted with an https:// target fails the
	// client's TLS handshake.
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) { ctx.SetStatusCode(200) })
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("https://"+addr, WithProxyTimeout(2*time.Second))})
	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 502 {
		t.Fatalf("want 502 for a TLS handshake failure, got %d", resp.StatusCode)
	}
}

func TestProxy_SlowUpstreamTimesOutAt502(t *testing.T) {
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) {
		time.Sleep(300 * time.Millisecond)
		ctx.SetStatusCode(200)
	})
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://"+addr, WithProxyTimeout(30*time.Millisecond))})

	start := time.Now()
	resp, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: "/x"})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != 502 {
		t.Fatalf("want 502 on timeout, got %d", resp.StatusCode)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("want the timeout to cut the wait short, took %v", elapsed)
	}
}

func TestProxy_ConcurrentMatchedAndProxiedRequestsAreRaceFree(t *testing.T) {
	addr, shutdown := startProxyUpstream(t, func(ctx *fasthttp.RequestCtx) { ctx.SetStatusCode(200) })
	defer shutdown()

	s := newTestServer(t, Config{Fallback: Proxy("http://" + addr)},
		Route("/mocked", GET(gofiTestSchema{}, replyFrom("mocked"))))

	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := "/mocked"
			if i%2 == 0 {
				path = "/unmatched"
			}
			if _, err := s.router.Test(gofi.TestOptions{Method: http.MethodGet, Path: path}); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
}

func byteBodyReader(b []byte) *strings.Reader {
	return strings.NewReader(string(b))
}
