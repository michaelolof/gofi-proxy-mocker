package acceptanceapp

import (
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type paymentError struct {
	Code    string `json:"code" faker:"-"`
	TraceID string `json:"trace_id" faker:"uuid_hyphenated"`
}

type paymentDeclined struct {
	Body paymentError `validate:"required"`
}

type createPaymentSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id" validate:"required"`
		}
		Header struct {
			Scenario string `json:"x-scenario"`
		}
	}
	PaymentRequired paymentDeclined
}

// Routes returns the acceptance example route graph using only the public mock API.
func Routes() mock.Routes {
	return mock.Group("/payments",
		mock.Route("/:id",
			mock.POST(createPaymentSchema{}, func(m *mock.Method[createPaymentSchema]) {
				m.Info(mock.Operation{ID: "createPayment", Tags: []string{"payments"}})
				m.ResponseFields("code", "trace_id")
				m.Case("declined-card").
					When(func(s *createPaymentSchema) bool {
						return s.Request.Header.Scenario == "declined"
					}).
					Fake(mock.TaggedFields()).
					Reply(http.StatusPaymentRequired, paymentDeclined{
						Body: paymentError{Code: "card_declined"},
					})
			}),
		),
	)
}

// New builds the standalone acceptance example server.
func New(upstreamURL string) (*mock.Server, error) {
	return mock.New(mock.Config{
		Address:               ":0",
		Fallback:              mock.Proxy(upstreamURL),
		Docs:                  mock.Docs{Enabled: true, Title: "Payments mock", Version: "1.0.0"},
		ResponseFields:        mock.ResponseFields{Enabled: true},
		BehaviorSessionHeader: "X-Mock-Session",
		Behaviors: map[string]mock.Behaviors{
			"/payments": {Retry: &mock.RetryBehavior{Count: 2}},
		},
	}, Routes())
}
