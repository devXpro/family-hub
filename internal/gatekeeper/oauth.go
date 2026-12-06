package gatekeeper

import (
	"fmt"

	"github.com/caarlos0/env/v11"
)

// OAuthConfig holds the OAuth hardening switches, which the gatekeeper's oauth takes as
// options. The env names are shown without the hub's FH_ prefix. internal/config does not read them, so the OAuth
// server's constructor reads them itself (LoadOAuthConfig).
type OAuthConfig struct {
	// ConsentStepUp is the policy for approving a new grant: stepup (a fresh passkey assertion; a sign-in counts for
	// 5 minutes) or off (one click). Reconnecting an existing grant is one click either way.
	ConsentStepUp string `env:"CONSENT_STEPUP" envDefault:"stepup"`
	// TxnBinding is on or off: on binds an authorize transaction to the browser that started it with the
	// __Host-fh_txn cookie. Off only for an assistant window that loses the cookie.
	TxnBinding string `env:"OAUTH_TXN_BINDING" envDefault:"on"`
	// ConnectorCallback is refuse or allow: whether ChatGPT's per-connector callback /connector/oauth/<id> is
	// accepted, at registration, in client metadata documents and at every authorize. refuse (the default) closes
	// the callback mix-up between connectors; ChatGPT's and Claude's connectors use their generic callbacks. allow is an opt-in for a
	// ChatGPT connector that offers only the per-connector callback, and reopens that mix-up.
	ConnectorCallback string `env:"OAUTH_CONNECTOR_CALLBACK" envDefault:"refuse"`
}

// settings is a checked OAuthConfig.
type settings struct {
	stepUp    bool // approving a new grant needs a fresh step-up
	binding   bool // transactions are bound to the browser that started them
	connector bool // ChatGPT's /connector/oauth/<id> callbacks are accepted
}

// LoadOAuthConfig reads OAuthConfig from the FH_* environment.
func LoadOAuthConfig() (OAuthConfig, error) {
	return parseOAuthConfig(nil)
}

// parseOAuthConfig reads OAuthConfig from environ, or from the process environment when environ is nil.
func parseOAuthConfig(environ map[string]string) (OAuthConfig, error) {
	opts := env.Options{Prefix: "FH_", Environment: environ}
	c, err := env.ParseAsWithOptions[OAuthConfig](opts)
	if err != nil {
		return OAuthConfig{}, fmt.Errorf("oauth: config: %w", err)
	}
	return c, nil
}

// settings checks c. A value the hub does not know stops the start, so a typo never weakens a switch.
func (c OAuthConfig) settings() (settings, error) {
	stepUp, err := choice("FH_CONSENT_STEPUP", c.ConsentStepUp, "stepup", "off")
	if err != nil {
		return settings{}, err
	}
	binding, err := choice("FH_OAUTH_TXN_BINDING", c.TxnBinding, "on", "off")
	if err != nil {
		return settings{}, err
	}
	connector, err := choice("FH_OAUTH_CONNECTOR_CALLBACK", c.ConnectorCallback, "allow", "refuse")
	if err != nil {
		return settings{}, err
	}
	return settings{stepUp: stepUp, binding: binding, connector: connector}, nil
}

// choice reports whether value is yes; it must be yes or no.
func choice(name, value, yes, no string) (bool, error) {
	switch value {
	case yes:
		return true, nil
	case no:
		return false, nil
	}
	return false, fmt.Errorf("oauth: %s must be %s or %s, got %q", name, yes, no, value)
}
