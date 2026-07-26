package mock

// DeliveryContext carries the resolved response and match identity through
// the delivery middleware chain. Its fields are filled in once the resolver
// and delivery pipeline exist; only the type shape is fixed here so route
// declarations can reference it.
type DeliveryContext struct{}

// DeliveryNext continues the delivery middleware chain.
type DeliveryNext func(*DeliveryContext) error

// DeliveryMiddleware observes or replaces a resolved response before
// delivery. Installed globally, per group, or per operation.
type DeliveryMiddleware func(*DeliveryContext, DeliveryNext) error
