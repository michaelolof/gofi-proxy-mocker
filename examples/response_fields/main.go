package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type paymentSchema struct {
	Ok paymentReply
}

type paymentReply struct {
	Body struct {
		Code    string `json:"code"`
		TraceID string `json:"trace_id"`
		Status  string `json:"status"`
	}
}

func routes() mock.Routes {
	return mock.Route("/payments/preview", mock.GET(paymentSchema{}, func(m *mock.Method[paymentSchema]) {
		m.Info(mock.Operation{ID: "previewPayment", Tags: []string{"payments"}})
		m.ResponseFields("code", "trace_id")
		m.Default().Reply(http.StatusOK, paymentReply{Body: struct {
			Code    string `json:"code"`
			TraceID string `json:"trace_id"`
			Status  string `json:"status"`
		}{Code: "approved", TraceID: "trace_static", Status: "ok"}})
	}))
}

func main() {
	server, err := mock.New(mock.Config{
		Address:        ":4000",
		ResponseFields: mock.ResponseFields{Enabled: true},
	}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
