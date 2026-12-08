package main

import (
	"kpo-3/internal/gateway"
	"kpo-3/internal/httpx"
	"log"
)

func main() {
	s, err := gateway.New(httpx.Env("DATA_DIR", "data/gateway"), httpx.Env("STORE_URL", "http://localhost:8081"), httpx.Env("ANALYSIS_URL", "http://localhost:8082"))
	if err != nil {
		log.Fatal(err)
	}
	httpx.Serve(httpx.Env("ADDR", ":8080"), s.Handler())
}
