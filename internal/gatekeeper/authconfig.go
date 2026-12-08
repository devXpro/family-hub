package gatekeeper

import (
	"fmt"

	"github.com/caarlos0/env/v11"
)

// AuthConfig holds the sign-in switches of the FH_* environment that the gatekeeper's auth takes as options. The env
// names are shown without the hub's FH_ prefix. internal/config does not read them, so newAuth reads them itself.
type AuthConfig struct {
	// OperatorLinks is on or off (the default): on adds the admin command `hub admin issue-link device <person-id>`,
	// a device link with a token the operator supplies, which a nightly-reset demo server re-issues for app review.
	// For a demo server only.
	OperatorLinks string `env:"OPERATOR_LINKS" envDefault:"off"`
}

// parseAuthConfig reads AuthConfig from environ, or from the process environment when environ is nil, and returns
// whether operator links are on. A value the hub does not know stops the start.
func parseAuthConfig(environ map[string]string) (operatorLinks bool, err error) {
	c, err := env.ParseAsWithOptions[AuthConfig](env.Options{Prefix: "FH_", Environment: environ})
	if err != nil {
		return false, fmt.Errorf("auth: config: %w", err)
	}
	switch c.OperatorLinks {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("auth: FH_OPERATOR_LINKS must be on or off, got %q", c.OperatorLinks)
}
