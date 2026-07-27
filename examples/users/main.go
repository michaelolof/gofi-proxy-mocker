package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type userSchema struct {
	Request struct {
		Path struct {
			ID string `json:"id"`
		}
	}
	Ok        userReply
	Created   userReply
	NoContent userReply
}

type userReply struct {
	Body struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
}

func routes() mock.Routes {
	return mock.Group("/users",
		mock.Route("",
			mock.GET(userSchema{}, func(m *mock.Method[userSchema]) {
				m.Info(mock.Operation{ID: "listUsers", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, userReply{Body: struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}{ID: "u1", Name: "Grace"}})
			}),
			mock.POST(userSchema{}, func(m *mock.Method[userSchema]) {
				m.Info(mock.Operation{ID: "createUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusCreated, userReply{Body: struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}{ID: "new_user", Name: "Ada"}})
			}),
		),
		mock.Route("/:id",
			mock.GET(userSchema{}, func(m *mock.Method[userSchema]) {
				m.Info(mock.Operation{ID: "getUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, userReply{Body: struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}{ID: "u1", Name: "Grace"}})
			}),
			mock.PATCH(userSchema{}, func(m *mock.Method[userSchema]) {
				m.Info(mock.Operation{ID: "updateUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusOK, userReply{Body: struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				}{ID: "u1", Name: "Grace Hopper"}})
			}),
			mock.DELETE(userSchema{}, func(m *mock.Method[userSchema]) {
				m.Info(mock.Operation{ID: "deleteUser", Tags: []string{"users"}})
				m.Default().Reply(http.StatusNoContent, userReply{})
			}),
		),
	)
}

func main() {
	server, err := mock.New(mock.Config{Address: ":4000"}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
