.PHONY: test run-store run-analysis run-gateway up down

test:
	go test -race ./...
	go vet ./...

run-store:
	go run ./cmd/store

run-analysis:
	go run ./cmd/analysis

run-gateway:
	go run ./cmd/gateway

up:
	docker compose up --build -d

down:
	docker compose down
