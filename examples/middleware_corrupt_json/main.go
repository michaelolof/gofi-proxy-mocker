package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type debugSchema struct {
	Ok struct {
		Body struct {
			Message string `json:"message"`
		}
	}
}

func corruptJSON(ctx *mock.DeliveryContext, next mock.DeliveryNext) error {
	if ctx.Request.Headers.Get("X-Debug-Corrupt") == "1" {
		return ctx.SendRaw(http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{"broken":`))
	}
	return next(ctx)
}

func routes() mock.Routes {
	return mock.WithMiddleware(corruptJSON,
		mock.Route("/debug/json", mock.GET(debugSchema{}, func(m *mock.Method[debugSchema]) {
			m.Info(mock.Operation{ID: "debugJson"})
			m.Default().Reply(http.StatusOK, struct {
				Body struct {
					Message string `json:"message"`
				}
			}{Body: struct {
				Message string `json:"message"`
			}{Message: "healthy"}})
		})),
	)
}

func main() {
	server, err := mock.New(mock.Config{Address: ":4000"}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
