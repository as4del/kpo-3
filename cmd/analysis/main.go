package main

import (
	"kpo-3/internal/analysis"
	"kpo-3/internal/httpx"
	"log"
)

func main() {
	s, err := analysis.New(httpx.Env("DATA_DIR", "data/analysis"), httpx.Env("STORE_URL", "http://localhost:8081"))
	if err != nil {
		log.Fatal(err)
	}
	httpx.Serve(httpx.Env("ADDR", ":8082"), s.Handler())
}
