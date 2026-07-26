package mock

import (
	"net/http"
	"time"
)

// DeliveryContext carries the resolved response and match identity through
// the delivery middleware chain.
type DeliveryContext struct {
	Request   *Request
	Operation OperationMatch
	Case      CaseMatch
	Response  *ResponseValue
	Fields    map[string]any
}

func (c *DeliveryContext) Wait(duration time.Duration) error {
	if c == nil || c.Request == nil {
		return nil
	}
	return waitDelay(c.Request.Context, duration)
}

func (c *DeliveryContext) SendRaw(status int, headers http.Header, body []byte) error {
	return nil
}

func (c *DeliveryContext) CloseConnection() error {
	return nil
}

func (c *DeliveryContext) Hang() error {
	return nil
}

// DeliveryNext continues the delivery middleware chain.
type DeliveryNext func(*DeliveryContext) error

// DeliveryMiddleware observes or replaces a resolved response before
// delivery. Installed globally, per group, or per operation.
type DeliveryMiddleware func(*DeliveryContext, DeliveryNext) error
