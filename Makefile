# Run these inside the flake's dev shell, for example
#   nix develop --command make build
.PHONY: build test lint secrets check dev
build:
	CGO_ENABLED=0 go build -o bin/ ./cmd/rex-mail ./cmd/rex-mailctl

test:
	go vet ./...
	go test ./...

lint:
	go vet ./...
	@files=$$(gofmt -l .) || exit 1; \
	if [ -n "$$files" ]; then echo "gofmt wants to change:"; echo "$$files"; exit 1; fi

# The files as they are now. CI also scans the history.
secrets:
	gitleaks dir --no-banner --redact .

check: build test lint secrets

dev: build
	CGO_ENABLED=0 go build -o bin/rex-mail-devimap ./cmd/rex-mail-devimap
	scripts/dev-server.sh
