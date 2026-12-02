.PHONY: run build test vet eval pg-test
run:
	go run ./cmd/mergecheck
build:
	go build -trimpath -o bin/mergecheck ./cmd/mergecheck
	go build -trimpath -o bin/mc-eval ./cmd/mc-eval
test:
	go test ./...
vet:
	test -z "$$(gofmt -l .)" && go vet ./...
eval:
	go run ./cmd/mc-eval -split all
# needs a Postgres: make pg-test PG_TEST_DSN='postgres://user:pass@localhost/db?sslmode=disable'
pg-test:
	PG_TEST_DSN='$(PG_TEST_DSN)' go test -count=1 ./internal/store ./internal/pipeline
