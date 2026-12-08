package main

import (
	"kpo-3/internal/httpx"
	"kpo-3/internal/store"
	"log"
)

func main() {
	s, err := store.New(httpx.Env("DATA_DIR", "data/store"))
	if err != nil {
		log.Fatal(err)
	}
	httpx.Serve(httpx.Env("ADDR", ":8081"), s.Handler())
}
