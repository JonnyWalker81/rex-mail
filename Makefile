# Run these inside the flake's dev shell, for example
#   nix develop --command make build
.PHONY: build test dev
build:
	CGO_ENABLED=0 go build -o bin/ ./cmd/rex-mail ./cmd/rex-mailctl

test:
	go vet ./...
	go test ./...

dev: build
	CGO_ENABLED=0 go build -o bin/rex-mail-devimap ./cmd/rex-mail-devimap
	scripts/dev-server.sh
