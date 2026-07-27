package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type getUserSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id" validate:"required"`
		}
	}
	Ok userOK
}

type userOK struct {
	Body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
}

func routes() mock.Routes {
	return mock.Group("/users",
		mock.Route("/:id", mock.GET(getUserSchema{}, func(m *mock.Method[getUserSchema]) {
			m.Info(mock.Operation{ID: "getUser", Summary: "Return a mocked user", Tags: []string{"users"}})
			m.Default().Reply(http.StatusOK, userOK{Body: struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}{ID: "user_123", Name: "Grace"}})
		})),
	)
}

func main() {
	server, err := mock.New(mock.Config{
		Address: ":4000",
		Docs:    mock.Docs{Enabled: true, Title: "Users mock", Version: "1.0.0"},
	}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
