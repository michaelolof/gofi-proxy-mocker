package main

import (
	"log"
	"os"

	acceptanceapp "github.com/michaelolof/gofi-proxy-mocker/examples/acceptanceapp/app"
)

func main() {
	upstreamURL := os.Getenv("UPSTREAM_URL")
	if upstreamURL == "" {
		log.Fatal("set UPSTREAM_URL")
	}
	server, err := acceptanceapp.New(upstreamURL)
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Listen())
}
