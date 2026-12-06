module github.com/devXpro/family-hub/examples/hello

go 1.26.0

toolchain go1.26.11

require (
	github.com/devXpro/family-hub v0.0.0
	github.com/modelcontextprotocol/go-sdk v1.9.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)

// The example lives in the hub's repo and builds against its contract package. The module directory is the
// Docker build context, so the dependencies are vendored: `go -C examples/hello mod vendor` after a change
// to pkg/contract or pkg/conformance. A module in its own repo requires a tagged family-hub version instead.
replace github.com/devXpro/family-hub => ../..
