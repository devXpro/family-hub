package core

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AppLinks are the settings of the hub's iPhone app ("Family Hub AI"), from FH_APPLE_APP_IDS, FH_APP_SCHEME,
// FH_APP_STORE_URL and FH_APP_NAME. Each is optional and the zero value sets none: no apple-app-site-association, no "Open in the
// app" and no App Store banner. The rules are MCP Gatekeeper's docs/NATIVE.md, "Links, QR codes and app links".
type AppLinks struct {
	// AppleAppIDs are the apps, "<TEAMID>.<bundle id>", that /.well-known/apple-app-site-association names for
	// universal links (/join) and shared web credentials (passkeys). Only an operator who builds the app with the
	// hub's domain built in needs them.
	AppleAppIDs []string
	// Scheme is the app's custom URI scheme without "://", e.g. "familyhub": the web's "Open in the app" opens
	// <scheme>://open?hub=<public URL>, which never carries a token. "" is none.
	Scheme string
	// AppStoreURL is the app's page, https://apps.apple.com/…/id<number>: "Get the app" and the Smart App Banner.
	// "" is none.
	AppStoreURL string
	// Name is the app's name for the web's hint, "paste the link into <name>" (FH_APP_NAME); the web page falls back
	// to a generic wording without it. "" is none.
	Name string
	// Android says the hub also serves the Android app (AndroidApp.On), which takes the same Scheme: the web then
	// offers "Open in the app" on Android phones too.
	Android bool
}

// The official app's settings, which FH_APP_SCHEME and FH_APP_NAME take when they are unset or blank, and the value
// that sets none (docs/INSTALL.md, "The iPhone app").
const (
	OfficialAppScheme = "familyhub"
	OfficialAppName   = "Family Hub AI"
	// AppLinkOff in FH_APP_SCHEME, FH_APP_STORE_URL or FH_APP_NAME sets none: FH_APP_SCHEME=off turns the app off.
	AppLinkOff = "off"
)

// AppStoreID is the numeric App Store id at the end of AppStoreURL, e.g. "1234567890"; "" without a URL.
func (l AppLinks) AppStoreID() string {
	id, _ := appStoreID(l.AppStoreURL)
	return id
}

// The rules of the app-link settings.
var (
	// appleAppIDPattern is a 10-character Team ID, a dot and a bundle id (letters, digits, "-", dot-separated).
	appleAppIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}\.[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*$`)
	// uriSchemePattern is RFC 3986's scheme, in lower case.
	uriSchemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
	// appStoreIDPattern is the last path segment of an App Store URL.
	appStoreIDPattern = regexp.MustCompile(`^id([0-9]{1,20})$`)
)

const (
	maxAppleAppID  = 10 + 1 + 155 // a Team ID, the dot and the longest bundle id App Store Connect takes
	maxURIScheme   = 64
	maxAppStoreURL = 512
	maxAppName     = 40
	appStoreHost   = "apps.apple.com"
)

// reservedSchemes are the schemes a browser or the system handles itself: an app cannot own them, and the web must
// never navigate to one of them as "Open in the app".
var reservedSchemes = []string{
	"about", "blob", "data", "facetime", "facetime-audio", "file", "ftp", "http", "https", "itms", "itms-apps",
	"itms-appss", "javascript", "mailto", "maps", "sms", "tel", "vbscript", "ws", "wss",
}

// ParseAppleAppIDs reads FH_APPLE_APP_IDS: app ids separated by ",", each "<TEAMID>.<bundle id>", e.g.
// "ABCDE12345.com.example.familyhub". Blank is none.
func ParseAppleAppIDs(s string) ([]string, error) {
	var ids []string
	for _, id := range splitList(s) {
		switch {
		case len(id) > maxAppleAppID || !appleAppIDPattern.MatchString(id):
			return nil, fmt.Errorf("has %q, which is not <TEAMID>.<bundle id> (e.g. ABCDE12345.com.example.app)", id)
		case slices.Contains(ids, id):
			return nil, fmt.Errorf("has %q twice", id)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// CheckAppScheme checks FH_APP_SCHEME: an RFC 3986 scheme in lower case without "://", at most 64 characters, and
// none a browser or the system keeps for itself (http, https, javascript, data, mailto, tel, …). Blank is none.
func CheckAppScheme(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", nil
	case len(s) > maxURIScheme || !uriSchemePattern.MatchString(s):
		return "", fmt.Errorf("%q is not a URI scheme: a lowercase letter, then letters, digits, '+', '-' or '.', "+
			"at most %d, without \"://\" (e.g. familyhub)", s, maxURIScheme)
	case slices.Contains(reservedSchemes, s):
		return "", fmt.Errorf("%q is a scheme the browser or the system handles itself, not an app's", s)
	}
	return s, nil
}

// CheckAppName checks FH_APP_NAME: 1 to 40 characters (runes) with none of "/", ":", "@", "<" and ">", so that the
// name cannot pass for an address or a tag in the sentence the web builds around it. Surrounding blanks are cut; blank
// is none.
func CheckAppName(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", nil
	case utf8.RuneCountInString(s) > maxAppName:
		return "", fmt.Errorf("is longer than %d characters", maxAppName)
	case strings.ContainsAny(s, "/:@<>"):
		return "", fmt.Errorf("%q has one of / : @ < >, which an app's name may not", s)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%q has a control character", s)
		}
	}
	return s, nil
}

// CheckAppStoreURL checks FH_APP_STORE_URL: an https://apps.apple.com/ URL whose path ends in the app's id, e.g.
// https://apps.apple.com/app/id1234567890; a query is kept, a fragment, a port or credentials are refused. Blank is
// none.
func CheckAppStoreURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if _, ok := appStoreID(s); !ok {
		return "", fmt.Errorf("%q is not an App Store URL: https://%s/…/id<number>, without a fragment, port or "+
			"credentials (e.g. https://%s/app/id1234567890)", s, appStoreHost, appStoreHost)
	}
	return s, nil
}

// appStoreID is the number of an App Store URL that CheckAppStoreURL accepts.
func appStoreID(raw string) (string, bool) {
	if raw == "" || len(raw) > maxAppStoreURL {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != appStoreHost || u.User != nil || u.Fragment != "" ||
		strings.Contains(raw, "#") || u.Opaque != "" {
		return "", false
	}
	m := appStoreIDPattern.FindStringSubmatch(path.Base(u.Path))
	if m == nil || !strings.HasPrefix(u.Path, "/") {
		return "", false
	}
	return m[1], true
}
