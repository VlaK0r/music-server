.PHONY: fmt test vet check build db-migrate db-status db-check library-init library-scan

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


library-init:
	go run ./cmd/music-server library init --root "$$MUSIC_ROOT"

library-scan:
	go run ./cmd/music-server library scan --root-id "$$MUSIC_ROOT_ID"
