package main

import (
	"log"
	"net/http"
	"os"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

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

type paymentDeclined struct {
	Body struct {
		Code string `json:"code"`
	}
}

func routes() mock.Routes {
	return mock.Group("/payments",
		mock.Route("/:id", mock.POST(createPaymentSchema{}, func(m *mock.Method[createPaymentSchema]) {
			m.Info(mock.Operation{ID: "createPayment", Summary: "Mock declined cards, proxy the rest", Tags: []string{"payments"}})
			m.Case("declined-card").
				When(func(s *createPaymentSchema) bool { return s.Request.Header.Scenario == "declined" }).
				Reply(http.StatusPaymentRequired, paymentDeclined{Body: struct {
					Code string `json:"code"`
				}{Code: "card_declined"}})
		})),
	)
}

func main() {
	upstreamURL := os.Getenv("UPSTREAM_URL")
	if upstreamURL == "" {
		log.Fatal("set UPSTREAM_URL")
	}
	server, err := mock.New(mock.Config{
		Address:  ":4000",
		Fallback: mock.Proxy(upstreamURL),
		Docs:     mock.Docs{Enabled: true, Title: "Payments mock", Version: "1.0.0"},
	}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
