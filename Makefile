.PHONY: lint test vuln build web

# PKGS narrows lint and test to some packages, e.g. `make -C <repo> lint PKGS=./internal/auth/...`.
PKGS ?= ./...

lint:
	golangci-lint run $(PKGS)

test:
	go test -race $(PKGS)

# Known vulnerabilities reachable from the code (the go.mod toolchain's standard library and every module).
# examples/hello/ is a Go module of its own, so it is scanned from its own directory, as CI does.
vuln:
	@for dir in . examples/hello; do \
		echo "govulncheck $$dir"; \
		(cd $$dir && go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...) || exit 1; \
	done

# The hub embeds the admin SPA (internal/web/dist), so the SPA is built first.
build: web
	@for cmd in hub deployer hubctl; do \
		if [ -d cmd/$$cmd ]; then go build -o bin/$$cmd ./cmd/$$cmd; else echo "cmd/$$cmd not present yet, skipping"; fi; \
	done

web:
	@if [ -d web ]; then npm --prefix web ci --ignore-scripts && npm --prefix web run build; else echo "web/ not present yet, skipping"; fi
