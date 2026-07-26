package mock

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/michaelolof/gofi"
	"github.com/michaelolof/gofi-proxy-mocker/internal/reflectutil"
	"github.com/valyala/fasthttp"
)

// DeliveryContext carries the resolved response and match identity through
// the delivery middleware chain.
type DeliveryContext struct {
	Request   *Request
	Operation OperationMatch
	Case      CaseMatch
	Response  *ResponseValue
	Fields    map[string]any

	control *deliveryControl
}

func (c *DeliveryContext) Wait(duration time.Duration) error {
	if c == nil || c.Request == nil {
		return nil
	}
	return waitDelay(c.Request.Context, duration)
}

func (c *DeliveryContext) SendRaw(status int, headers http.Header, body []byte) error {
	if c == nil || c.control == nil {
		return errors.New("mock: raw send is unavailable outside delivery middleware")
	}
	return c.control.sendRaw(status, headers, body)
}

func (c *DeliveryContext) CloseConnection() error {
	if c == nil || c.control == nil {
		return errors.New("mock: connection close is unavailable outside delivery middleware")
	}
	return c.control.closeConnection()
}

func (c *DeliveryContext) Hang() error {
	if c == nil || c.control == nil {
		return errors.New("mock: hang is unavailable outside delivery middleware")
	}
	return c.control.hang()
}

// DeliveryNext continues the delivery middleware chain.
type DeliveryNext func(*DeliveryContext) error

// DeliveryMiddleware observes or replaces a resolved response before
// delivery. Installed globally, per group, or per operation.
type DeliveryMiddleware func(*DeliveryContext, DeliveryNext) error

type terminalAction uint8

const (
	terminalNone terminalAction = iota
	terminalRaw
	terminalClose
	terminalHang
)

type deliveryControl struct {
	gofiContext gofi.Context

	mu            sync.Mutex
	delivered     bool
	nextCompleted bool
	terminal      terminalAction
	claimed       map[string]struct{}

	sendRawHook         func(int, http.Header, []byte) error
	closeConnectionHook func() error
	hangHook            func() error
}

func newDeliveryControl(c gofi.Context) *deliveryControl {
	return &deliveryControl{gofiContext: c}
}

func (d *deliveryControl) sendRaw(status int, headers http.Header, body []byte) error {
	if err := d.beginTerminal(terminalRaw); err != nil {
		return err
	}
	if d.sendRawHook != nil {
		return d.sendRawHook(status, cloneHeader(headers), append([]byte(nil), body...))
	}

	w := d.gofiContext.Writer()
	for key, vals := range headers {
		for _, val := range vals {
			w.Header().Add(key, val)
		}
	}
	w.WriteHeader(status)
	_, err := w.Write(append([]byte(nil), body...))
	return err
}

func (d *deliveryControl) closeConnection() error {
	if err := d.beginTerminal(terminalClose); err != nil {
		return err
	}
	if d.closeConnectionHook != nil {
		return d.closeConnectionHook()
	}
	hardClose(d.gofiContext.Request().FastHTTPContext())
	return nil
}

func (d *deliveryControl) hang() error {
	if err := d.beginTerminal(terminalHang); err != nil {
		return err
	}
	if d.hangHook != nil {
		return d.hangHook()
	}
	return hangUntilDone(d.gofiContext.Request().FastHTTPContext())
}

func (d *deliveryControl) beginTerminal(action terminalAction) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.nextCompleted {
		return errors.New("mock: terminal delivery is not allowed after next has completed")
	}
	if d.delivered {
		return errors.New("mock: terminal delivery is not allowed after ordinary delivery")
	}
	if d.terminal != terminalNone {
		return errors.New("mock: terminal delivery has already been taken")
	}
	d.terminal = action
	return nil
}

func (d *deliveryControl) markDelivered() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminal != terminalNone {
		return errors.New("mock: ordinary delivery reached after terminal ownership")
	}
	if d.delivered {
		return errors.New("mock: ordinary delivery ran more than once")
	}
	d.delivered = true
	return nil
}

func (d *deliveryControl) noteNextCompleted() {
	d.mu.Lock()
	d.nextCompleted = true
	d.mu.Unlock()
}

func (d *deliveryControl) hasTerminalOwnership() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.terminal != terminalNone
}

func (d *deliveryControl) claimBehavior(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.claimed == nil {
		d.claimed = make(map[string]struct{})
	}
	if _, ok := d.claimed[name]; ok {
		return false
	}
	d.claimed[name] = struct{}{}
	return true
}

func chainDelivery(final DeliveryNext, middleware ...DeliveryMiddleware) DeliveryNext {
	next := final
	for i := len(middleware) - 1; i >= 0; i-- {
		current := middleware[i]
		downstream := next
		next = func(ctx *DeliveryContext) error {
			calledNext := false
			guardedNext := func(nextCtx *DeliveryContext) error {
				if calledNext {
					return errors.New("mock: delivery middleware called next more than once")
				}
				if nextCtx.control.hasTerminalOwnership() {
					return errors.New("mock: delivery middleware called next after terminal ownership")
				}
				calledNext = true
				err := downstream(nextCtx)
				nextCtx.control.noteNextCompleted()
				return err
			}

			err := func() (err error) {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("mock: middleware panicked: %v", r)
					}
				}()
				return current(ctx, guardedNext)
			}()
			if err != nil {
				return err
			}
			if !calledNext && !ctx.control.hasTerminalOwnership() {
				return errors.New("mock: delivery middleware returned without calling next or taking terminal ownership")
			}
			return nil
		}
	}
	return next
}

func finalDeliveryNext(ctx *DeliveryContext) error {
	if err := ctx.control.markDelivered(); err != nil {
		return err
	}
	return deliverResponse(ctx.control.gofiContext, *ctx.Response)
}

func buildDeliveryContext(control *deliveryControl, req *Request, result *resolvedCase) *DeliveryContext {
	response := result.response
	if response.Headers == nil {
		response.Headers = make(http.Header)
	} else {
		response.Headers = cloneHeader(response.Headers)
	}
	return &DeliveryContext{
		Request:   req,
		Operation: result.operation,
		Case:      result.caseMatch,
		Response:  &response,
		Fields:    cloneFieldInput(result.fieldInput),
		control:   control,
	}
}

func hardClose(ctx *fasthttp.RequestCtx) {
	ctx.HijackSetNoResponse(true)
	ctx.Hijack(func(c net.Conn) {
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		_ = c.Close()
	})
}

func hangUntilDone(ctx *fasthttp.RequestCtx) error {
	select {
	case <-isClientGone(ctx.Conn(), 20*time.Millisecond):
	case <-ctx.Done():
	}
	return nil
}

func isClientGone(conn net.Conn, pollEvery time.Duration) <-chan struct{} {
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		buf := make([]byte, 1)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(pollEvery))
			_, err := conn.Read(buf)
			if err == nil {
				continue
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			return
		}
	}()
	return gone
}

// HeaderBehavior activates middleware only when the named directive appears
// in the X-Mock-Behavior header. Unknown or malformed directives fail open.
func HeaderBehavior(name string, middleware DeliveryMiddleware) DeliveryMiddleware {
	directive := strings.TrimSpace(name)
	return func(ctx *DeliveryContext, next DeliveryNext) error {
		if directive == "" || middleware == nil {
			return next(ctx)
		}
		raw := ctx.Request.Headers.Get(defaultBehaviorHeader)
		if raw == "" {
			return next(ctx)
		}
		if !headerDirectivePresent(raw, directive) {
			return next(ctx)
		}
		if !ctx.control.claimBehavior(directive) {
			return next(ctx)
		}
		return middleware(ctx, next)
	}
}

const defaultBehaviorHeader = "X-Mock-Behavior"

func headerDirectivePresent(raw string, directive string) bool {
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name := part
		if idx := strings.Index(part, "="); idx >= 0 {
			name = strings.TrimSpace(part[:idx])
			if name == "" {
				continue
			}
		}
		if name == directive {
			return true
		}
	}
	return false
}

func cloneFieldInput(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	cloned, _ := reflectutil.Clone(in).(map[string]any)
	return cloned
}
