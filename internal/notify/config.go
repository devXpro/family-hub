package notify

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Defaults of FH_PUSH_RELAY and FH_APP_BUNDLES (docs/PUSH.md, "Configuration").
const (
	DefaultRelay   = "https://push.devxpro.net"
	DefaultBundles = "ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp"
	// RelayOff in FH_PUSH_RELAY turns pushes off.
	RelayOff = "off"
)

// Platforms of a device.
const (
	PlatformIOS     = "ios"
	PlatformWatchOS = "watchos"
	// PlatformAndroid is an Android app's. No default names it: a hub takes Android devices only once FH_APP_BUNDLES
	// names the app's applicationId (docs/PUSH.md, "Android").
	PlatformAndroid = "android"
)

// Config is the hub's push setting: FH_PUSH_RELAY, FH_APP_BUNDLES and FH_PUSH_RELAY_ANDROID, checked.
type Config struct {
	// Relay is the push relay's origin (no path, no trailing slash); empty: pushes are off.
	Relay string
	// AndroidRelay is the origin of the relay an Android device's pushes go through (FCM), when it is not Relay's:
	// the Firebase project belongs to whoever ships the Android app, not to the iPhone app's team. Empty: Relay.
	AndroidRelay string
	// Bundles maps a platform (PlatformIOS, PlatformWatchOS, PlatformAndroid) to the bundle id (on Android the
	// applicationId) whose devices may register.
	Bundles map[string]string
}

// On reports whether the hub sends pushes.
func (c Config) On() bool { return c.Relay != "" }

// RelayFor is the origin of the relay the pushes of a device of platform go through.
func (c Config) RelayFor(platform string) string {
	if platform == PlatformAndroid && c.AndroidRelay != "" {
		return c.AndroidRelay
	}
	return c.Relay
}

// WithAndroidRelay is c with FH_PUSH_RELAY_ANDROID: empty, Android pushes go through FH_PUSH_RELAY; else a relay's
// origin, with FH_PUSH_RELAY's rules. It needs pushes on.
func (c Config) WithAndroidRelay(relay string) (Config, error) {
	relay = strings.TrimSpace(relay)
	if relay == "" {
		return c, nil
	}
	if !c.On() {
		return Config{}, fmt.Errorf("FH_PUSH_RELAY_ANDROID is set but FH_PUSH_RELAY is %s: pushes are off", RelayOff)
	}
	origin, err := relayOrigin("FH_PUSH_RELAY_ANDROID", relay, "")
	if err != nil {
		return Config{}, err
	}
	c.AndroidRelay = origin
	return c, nil
}

// relayOrigin checks the relay setting name: an https origin without a path (http only for localhost), and returns it
// without a trailing slash. or ends the words of a value that is no URL at all.
func relayOrigin(name, relay, or string) (string, error) {
	u, err := url.Parse(relay)
	local := err == nil && isLocalhost(u.Hostname())
	switch {
	case err != nil || u.Host == "" || u.Opaque != "":
		return "", fmt.Errorf("%s %q is not a URL%s", name, relay, or)
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return "", fmt.Errorf("%s %q must be the relay's origin without credentials, query or fragment", name, relay)
	case u.Path != "" && u.Path != "/":
		// The relay's requests are signed over their path (pushrelay.SendPath), which a base path would change.
		return "", fmt.Errorf("%s %q must be the relay's origin without a path, e.g. %s", name, relay, DefaultRelay)
	case u.Scheme != "https" && (u.Scheme != "http" || !local):
		return "", fmt.Errorf("%s %q must use https", name, relay)
	}
	return strings.TrimSuffix(relay, "/"), nil
}

var (
	bundlePattern = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	// applicationIDPattern is Android's rule for an applicationId: two or more segments, each a letter and then
	// letters, digits or underscores.
	applicationIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
)

// maxBundle bounds a bundle id: Apple's own limit is 155 characters.
const maxBundle = 155

// ParseConfig reads FH_PUSH_RELAY (relay: an https origin without a path, http only for localhost, or RelayOff) and
// FH_APP_BUNDLES (bundles: platform:bundle pairs separated by ",", each platform at most once; android:<applicationId>
// is an Android app's). A hub that sends needs at least one bundle.
func ParseConfig(relay, bundles string) (Config, error) {
	var c Config
	relay = strings.TrimSpace(relay)
	if relay != RelayOff {
		origin, err := relayOrigin("FH_PUSH_RELAY", relay, fmt.Sprintf(" (or %q)", RelayOff))
		if err != nil {
			return Config{}, err
		}
		c.Relay = origin
	}
	c.Bundles = map[string]string{}
	for _, raw := range strings.Split(bundles, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		platform, bundle, ok := strings.Cut(raw, ":")
		platform, bundle = strings.TrimSpace(platform), strings.TrimSpace(bundle)
		switch {
		case !ok || platform != PlatformIOS && platform != PlatformWatchOS && platform != PlatformAndroid:
			return Config{}, fmt.Errorf("FH_APP_BUNDLES has %q, which is not ios:<bundle>, watchos:<bundle> or "+
				"android:<applicationId>", raw)
		case platform == PlatformAndroid && (len(bundle) > maxBundle || !applicationIDPattern.MatchString(bundle)):
			return Config{}, fmt.Errorf("FH_APP_BUNDLES has the applicationId %q, which is not an Android "+
				"applicationId", bundle)
		case platform != PlatformAndroid && (len(bundle) > maxBundle || !bundlePattern.MatchString(bundle)):
			return Config{}, fmt.Errorf("FH_APP_BUNDLES has the bundle %q, which is not a reverse-DNS bundle id", bundle)
		case c.Bundles[platform] != "":
			return Config{}, fmt.Errorf("FH_APP_BUNDLES names the platform %s twice", platform)
		}
		c.Bundles[platform] = bundle
	}
	if c.On() && len(c.Bundles) == 0 {
		return Config{}, fmt.Errorf("FH_APP_BUNDLES is empty, so no device could register; set it or FH_PUSH_RELAY=%s",
			RelayOff)
	}
	return c, nil
}

func isLocalhost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
