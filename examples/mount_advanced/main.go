package main

import (
	"log"
	"net/http"

	"github.com/michaelolof/gofi"
	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type healthSchema struct {
	Ok struct {
		Body struct {
			Status string `json:"status"`
		}
	}
}

func main() {
	server, err := mock.New(mock.Config{
		Docs: mock.Docs{Enabled: true, Title: "Embedded mock", Version: "1.0.0"},
	}, mock.Route("/mock/health", mock.GET(healthSchema{}, func(m *mock.Method[healthSchema]) {
		m.Info(mock.Operation{ID: "mockHealth"})
		m.Default().Reply(http.StatusOK, struct {
			Body struct {
				Status string `json:"status"`
			}
		}{Body: struct {
			Status string `json:"status"`
		}{Status: "ok"}})
	})))
	if err != nil {
		log.Fatal(err)
	}

	host := gofi.NewFasthttpServer()
	if err := server.Mount(host.Router(), mock.WithGlobalFallback()); err != nil {
		log.Fatal(err)
	}
	log.Fatal(host.Listen(":4000"))
}
