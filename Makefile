.PHONY: fmt test vet check build db-migrate db-status db-check

fmt:
	gofmt -w $$(find . -name '*.go' -type f)

test:
	go test ./...

vet:
	go vet ./...

check: test vet

build:
	go build ./cmd/music-server

db-migrate:
	go run ./cmd/music-server db migrate

db-status:
	go run ./cmd/music-server db status

db-check:
	go run ./cmd/music-server db check
