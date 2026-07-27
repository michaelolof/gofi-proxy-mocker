package main

import (
	"log"
	"net/http"

	mock "github.com/michaelolof/gofi-proxy-mocker"
)

type userBody struct {
	ID      string `json:"id" faker:"uuid_hyphenated"`
	Email   string `json:"email" faker:"email"`
	Name    string `json:"name" faker:"name"`
	Role    string `json:"role"`
	TraceID string `json:"trace_id" faker:"uuid_hyphenated"`
}

type listUsersSchema struct {
	Ok struct {
		Body struct {
			Users []userBody `json:"users"`
		}
	}
}

func routes() mock.Routes {
	return mock.Route("/users", mock.GET(listUsersSchema{}, func(m *mock.Method[listUsersSchema]) {
		m.Info(mock.Operation{ID: "listUsers", Tags: []string{"users"}})
		m.Fake(mock.TaggedFields())
		m.Default().Reply(http.StatusOK, mock.FakeSlice(listUsersSchema{}.Ok, func(out *struct {
			Body struct {
				Users []userBody `json:"users"`
			}
		}) *[]userBody {
			return &out.Body.Users
		}, 3, func(i int, item *userBody) {
			item.Role = "member"
		}, mock.TaggedFields()))
	}))
}

func main() {
	server, err := mock.New(mock.Config{Address: ":4000"}, routes())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
