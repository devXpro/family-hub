.PHONY: test lint vendor check

# Run from the repo root as `make -C examples/hello <target>`.
test:
	go test -race ./...

lint:
	golangci-lint run --config ../../.golangci.yml ./...

# Refresh vendor/ after a change to pkg/contract or pkg/conformance.
vendor:
	go mod tidy
	go mod vendor

# The full module check: static rules, docker build, a sandboxed run and the conformance suite.
check:
	go -C ../.. run ./cmd/hubctl module check examples/hello
