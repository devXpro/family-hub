package gatekeeper

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/caarlos0/env/v11"

	"github.com/devXpro/mcp-gatekeeper/auth"
)

// OfficialAppID is the App Attest ID, "<Team ID>.<bundle ID>", of the published iPhone app. It is public: the apps an
// operator builds under their own team replace it with FH_APP_ATTEST_APP_IDS.
const OfficialAppID = "V79UBK43S9.com.devxpro.familyhub"

// appIDPattern is the gatekeeper's rule for an App Attest app ID, checked here too so that the start error names the
// variable.
var appIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}\.[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*$`)

// AuthConfig holds the sign-in switches of the FH_* environment that the gatekeeper's auth takes as options. The env
// names are shown without the hub's FH_ prefix. internal/config does not read them, so newAuth reads them itself.
type AuthConfig struct {
	// OperatorLinks is on or off (the default): on adds the admin command `hub admin issue-link device <person-id>`,
	// a device link with a token the operator supplies, which a nightly-reset demo server re-issues for app review.
	// For a demo server only.
	OperatorLinks string `env:"OPERATOR_LINKS" envDefault:"off"`
	// AppAttestAppIDs are the iPhone apps whose App Attest attestation the app connect exchange accepts: a
	// comma-separated list of "<Team ID>.<bundle ID>", by default the official app. "none" switches attestation off.
	AppAttestAppIDs string `env:"APP_ATTEST_APP_IDS" envDefault:"V79UBK43S9.com.devxpro.familyhub"`
	// AppAttestDevelopment is on or off (the default): on also accepts keys of Apple's development environment, made
	// by apps run from Xcode on a device.
	AppAttestDevelopment string `env:"APP_ATTEST_DEVELOPMENT" envDefault:"off"`
}

// authSettings are the options AuthConfig maps to.
type authSettings struct {
	operatorLinks bool
	appAttest     *auth.AppAttest // nil: attestation is off
}

// parseAuthConfig reads AuthConfig from environ, or from the process environment when environ is nil. A value the
// hub does not know stops the start.
func parseAuthConfig(environ map[string]string) (authSettings, error) {
	c, err := env.ParseAsWithOptions[AuthConfig](env.Options{Prefix: "FH_", Environment: environ})
	if err != nil {
		return authSettings{}, fmt.Errorf("auth: config: %w", err)
	}
	var s authSettings
	if s.operatorLinks, err = onOff("FH_OPERATOR_LINKS", c.OperatorLinks); err != nil {
		return authSettings{}, err
	}
	dev, err := onOff("FH_APP_ATTEST_DEVELOPMENT", c.AppAttestDevelopment)
	if err != nil {
		return authSettings{}, err
	}
	// An empty list is the default, like an unset variable (compose passes empty values through).
	ids := strings.TrimSpace(c.AppAttestAppIDs)
	if ids == "" {
		ids = OfficialAppID
	}
	if ids == "none" {
		return s, nil
	}
	list := strings.Split(ids, ",")
	seen := make(map[string]bool, len(list))
	for i, id := range list {
		id = strings.TrimSpace(id)
		if !appIDPattern.MatchString(id) {
			return authSettings{}, fmt.Errorf("auth: FH_APP_ATTEST_APP_IDS: %q is not <TeamID>.<bundle id> (a "+
				"10-character Apple team ID in capitals or digits, a dot, the bundle id), or \"none\"", id)
		}
		if seen[id] {
			return authSettings{}, fmt.Errorf("auth: FH_APP_ATTEST_APP_IDS: %q is listed twice", id)
		}
		seen[id] = true
		list[i] = id
	}
	s.appAttest = &auth.AppAttest{AppIDs: list, AllowDevelopment: dev}
	return s, nil
}

func onOff(name, v string) (bool, error) {
	switch v {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("auth: %s must be on or off, got %q", name, v)
}
