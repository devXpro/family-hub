// Package config reads the hub's settings from the FH_* environment and hands every package
// its own config: core.Site, store.Config, identity.Config, AdminSock, deployclient.Config and the HTTP
// listener. A setting that is wrong stops the start with a message that names the variable.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/caarlos0/env/v11"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/store"
)

// Prefix is the prefix of every hub variable.
const Prefix = "FH_"

// Default networks (docs/INSTALL.md, Networks): deploy/compose.yml pins fh-edge to DefaultEdgeSubnet with ipam, and the
// deployer hands module networks out of DefaultModulePool (FD_SUBNET_POOL). The two never overlap.
const (
	DefaultEdgeSubnet = "10.230.0.0/24"
	DefaultModulePool = "10.231.0.0/16"
)

// AdminSocketName is the admin socket's file name inside the data directory.
const AdminSocketName = "admin.sock"

// The stack's edges (FH_EDGE): a Cloudflare Tunnel (deploy/compose.yml), the operator's own reverse proxy
// (compose.proxy.yml) or the stack's Caddy (compose.caddy.yml).
const (
	EdgeTunnel = "tunnel"
	EdgeProxy  = "proxy"
	EdgeCaddy  = "caddy"
)

// Config is the hub's environment. The env names are shown without the FH_ prefix.
type Config struct {
	// PublicURL is the origin the hub is reached at, e.g. https://hub.example.com: the OAuth issuer, the WebAuthn
	// origin and the base of every link. https only; plain http only for localhost.
	PublicURL string `env:"PUBLIC_URL,required"`
	// Listen is the HTTP listener inside the container.
	Listen string `env:"LISTEN" envDefault:":8080"`
	// DataDir is the hub's data directory (data/hub of the stack): keys/, admin.sock and the Mongo URI file.
	DataDir string `env:"DATA_DIR" envDefault:"/data"`
	// AdminSocket is the admin socket; empty is <DataDir>/admin.sock. Docker Desktop cannot chmod a socket on a host
	// bind mount, so a Mac test stack puts it on the container's tmpfs.
	AdminSocket string `env:"ADMIN_SOCKET"`
	// DeployerSocket is the deployer's unix socket.
	DeployerSocket string `env:"DEPLOYER_SOCKET" envDefault:"/run/family-hub/deployer.sock"`
	// ClientIP says where the client address comes from: cf-connecting-ip (behind cloudflared), x-forwarded-for
	// (behind one reverse proxy) or remote.
	ClientIP string `env:"CLIENT_IP" envDefault:"cf-connecting-ip"`
	// TrustedProxies are the peers allowed to name the client with CF-Connecting-IP or X-Forwarded-For: comma-separated
	// CIDRs or addresses, by default the fh-edge subnet (cloudflared, or the Docker gateway in proxy mode). From any
	// other peer both headers are deleted before the request is handled.
	TrustedProxies string `env:"TRUSTED_PROXIES" envDefault:"10.230.0.0/24"`
	// ModulePool is the address pool of the module networks (the deployer's FD_SUBNET_POOL). A request from a peer in
	// it gets 403: modules never call the hub. Comma-separated CIDRs.
	ModulePool string `env:"MODULE_POOL" envDefault:"10.231.0.0/16"`
	// LogLevel is debug, info, warn or error.
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`
	// NativeAppList declares the hub's native apps (core.ParseNativeApps), apps separated by ";", each
	// <id>:<name>[:<ports>[:<schemes>]], e.g. desk:Desk:8700:com.example.desk. Empty, the default, declares none: no
	// native app can register, and the app API refuses every token.
	NativeAppList string `env:"NATIVE_APPS"`

	// The iPhone app's links (core.AppLinks). AppleAppIDs are the comma-separated <TEAMID>.<bundle id> of
	// /.well-known/apple-app-site-association (empty: that path is 404); AppScheme is the app's custom URI scheme;
	// AppStoreURL is its https://apps.apple.com/…/id<number> page. AppScheme, AppStoreURL and AppName are the official
	// app's when unset or blank (core.OfficialAppScheme, none, core.OfficialAppName) and none when core.AppLinkOff, so
	// the official app connects to a hub nobody configured for it, and FH_APP_SCHEME=off turns it off.
	AppleAppIDs string `env:"APPLE_APP_IDS"`
	AppScheme   string `env:"APP_SCHEME"`
	AppStoreURL string `env:"APP_STORE_URL"`
	// AppName is the app's name in the web's "paste the link into <name>" hint, 1 to 40 characters without / : @ < >.
	AppName string `env:"APP_NAME"`
	// AppConnectMode is on (the default; blank is on too) or off: off is for a demo server only. The hub then does not
	// announce app connect in its discovery document and has no app connect routes, so the iPhone app takes its
	// older path (a one-time link redeemed by the app itself, with its own key); /connect-app says that no app is set
	// up, as with FH_APP_SCHEME=off. Device links, operator links and the app's sessions are unaffected.
	AppConnectMode string `env:"APP_CONNECT" envDefault:"on"`

	// PushRelay is the push relay's origin (no path), or "off" (docs/PUSH.md, "Configuration"); AppBundles are the
	// platform:bundle pairs of the app whose devices may register (notify.ParseConfig).
	PushRelay  string `env:"PUSH_RELAY" envDefault:"https://push.devxpro.net"`
	AppBundles string `env:"APP_BUNDLES" envDefault:"ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp"`
	// PushRelayAndroid is the relay of an Android app's pushes (FCM) when it is not PushRelay's; empty: PushRelay's.
	PushRelayAndroid string `env:"PUSH_RELAY_ANDROID"`
	// AndroidCertDigests are the SHA-256 digests of the certificates the Android app is signed with, separated by ","
	// (core.ParseCertDigests). With the app's applicationId in AppBundles (android:<applicationId>) the hub serves
	// the Android app as it serves the iPhone app (core.AndroidApp); empty, the default, serves none.
	AndroidCertDigests string `env:"APP_ANDROID_CERT_DIGESTS"`

	// TunnelDir holds the cloudflared config and credentials (data/tunnel of the stack), at the same path in the
	// hub and in the cloudflared container, so the paths inside config.yml work in both.
	TunnelDir string `env:"TUNNEL_DIR" envDefault:"/etc/cloudflared"`
	// TunnelService is where cloudflared sends the traffic: the hub on the fh-edge network.
	TunnelService string `env:"TUNNEL_SERVICE" envDefault:"http://fh-hub:8080"`
	// Cloudflared is the cloudflared binary `hub admin cloudflare connect` runs.
	Cloudflared string `env:"CLOUDFLARED" envDefault:"cloudflared"`
	// Edge is what serves the hub to the internet, as the stack's compose files set it: EdgeTunnel, EdgeProxy or
	// EdgeCaddy; empty when unknown (outside the stack). Only the words of `hub admin status` depend on it.
	Edge string `env:"EDGE"`

	// Store is the hub's Mongo: FH_MONGO_URI_FILE (required), FH_MONGO_DATABASE, FH_MONGO_CONNECT_TIMEOUT,
	// FH_MONGO_OP_TIMEOUT.
	Store store.Config

	// level, trusted and modulePool are LogLevel, TrustedProxies and ModulePool parsed.
	level      zapcore.Level
	trusted    []netip.Prefix
	modulePool []netip.Prefix
	// apps is NativeAppList parsed.
	apps core.NativeApps
	// appLinks are AppleAppIDs, AppScheme, AppStoreURL and AppName checked.
	appLinks core.AppLinks
	// push is PushRelay and AppBundles checked.
	push notify.Config
	// android is the android: entry of AppBundles and AndroidCertDigests checked.
	android core.AndroidApp
	// appConnectOff is AppConnectMode == off.
	appConnectOff bool
}

// Load reads Config from environ, or from the process environment when environ is nil, and checks it.
func Load(environ map[string]string) (Config, error) {
	opts := env.Options{Prefix: Prefix}
	if environ != nil {
		opts.Environment = environ
	}
	c, err := env.ParseAsWithOptions[Config](opts)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := c.check(); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return c, nil
}

// check validates and normalizes c.
func (c *Config) check() error {
	origin, err := checkPublicURL(c.PublicURL)
	if err != nil {
		return err
	}
	c.PublicURL = origin
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("%sLISTEN %q is not host:port (e.g. :8080)", Prefix, c.Listen)
	}
	if !filepath.IsAbs(c.DataDir) {
		return fmt.Errorf("%sDATA_DIR must be an absolute path, got %q", Prefix, c.DataDir)
	}
	if c.AdminSocket != "" && !filepath.IsAbs(c.AdminSocket) {
		return fmt.Errorf("%sADMIN_SOCKET must be an absolute path, got %q", Prefix, c.AdminSocket)
	}
	if !filepath.IsAbs(c.DeployerSocket) {
		return fmt.Errorf("%sDEPLOYER_SOCKET must be an absolute path, got %q", Prefix, c.DeployerSocket)
	}
	if !filepath.IsAbs(c.TunnelDir) {
		return fmt.Errorf("%sTUNNEL_DIR must be an absolute path, got %q", Prefix, c.TunnelDir)
	}
	if u, err := url.Parse(c.TunnelService); err != nil || u.Scheme != "http" || u.Host == "" {
		return fmt.Errorf("%sTUNNEL_SERVICE %q is not an http:// URL", Prefix, c.TunnelService)
	}
	switch core.ClientIPMode(c.ClientIP) {
	case core.ClientIPCloudflare, core.ClientIPForwarded, core.ClientIPRemote:
	default:
		return fmt.Errorf("%sCLIENT_IP %q is not one of cf-connecting-ip, x-forwarded-for, remote", Prefix, c.ClientIP)
	}
	switch c.Edge {
	case "", EdgeTunnel, EdgeProxy, EdgeCaddy:
	default:
		return fmt.Errorf("%sEDGE %q is not one of tunnel, proxy, caddy", Prefix, c.Edge)
	}
	if c.trusted, err = parsePrefixes(c.TrustedProxies); err != nil {
		return fmt.Errorf("%sTRUSTED_PROXIES %w", Prefix, err)
	}
	if c.modulePool, err = parsePrefixes(c.ModulePool); err != nil {
		return fmt.Errorf("%sMODULE_POOL %w", Prefix, err)
	}
	for _, t := range c.trusted {
		for _, m := range c.modulePool {
			if t.Overlaps(m) {
				return fmt.Errorf("%sTRUSTED_PROXIES %s overlaps %sMODULE_POOL %s: a module would be trusted to name "+
					"the client", Prefix, t, Prefix, m)
			}
		}
	}
	if c.level, err = zapcore.ParseLevel(c.LogLevel); err != nil {
		return fmt.Errorf("%sLOG_LEVEL %q is not debug, info, warn or error", Prefix, c.LogLevel)
	}
	if c.apps, err = core.ParseNativeApps(c.NativeAppList); err != nil {
		return fmt.Errorf("%sNATIVE_APPS %w", Prefix, err)
	}
	if c.appLinks.AppleAppIDs, err = core.ParseAppleAppIDs(c.AppleAppIDs); err != nil {
		return fmt.Errorf("%sAPPLE_APP_IDS %w", Prefix, err)
	}
	if c.appLinks.Scheme, err = core.CheckAppScheme(appSetting(c.AppScheme, core.OfficialAppScheme)); err != nil {
		return fmt.Errorf("%sAPP_SCHEME %w", Prefix, err)
	}
	if c.appLinks.AppStoreURL, err = core.CheckAppStoreURL(appSetting(c.AppStoreURL, "")); err != nil {
		return fmt.Errorf("%sAPP_STORE_URL %w", Prefix, err)
	}
	if c.appLinks.Name, err = core.CheckAppName(appSetting(c.AppName, core.OfficialAppName)); err != nil {
		return fmt.Errorf("%sAPP_NAME %w", Prefix, err)
	}
	switch strings.TrimSpace(c.AppConnectMode) {
	case "", "on":
	case "off":
		// The page has no app to hand a code to: /connect-app says so, and the web offers no "Open in the app".
		c.appConnectOff = true
		c.appLinks.Scheme = ""
	default:
		return fmt.Errorf("%sAPP_CONNECT must be on or off, got %q", Prefix, c.AppConnectMode)
	}
	if c.push, err = notify.ParseConfig(c.PushRelay, c.AppBundles); err == nil {
		c.push, err = c.push.WithAndroidRelay(c.PushRelayAndroid)
	}
	if err != nil {
		return err
	}
	if c.android.CertDigests, err = core.ParseCertDigests(c.AndroidCertDigests); err != nil {
		return fmt.Errorf("%sAPP_ANDROID_CERT_DIGESTS %w", Prefix, err)
	}
	if len(c.android.CertDigests) > 0 {
		if c.android.Package = c.push.Bundles[notify.PlatformAndroid]; c.android.Package == "" {
			return fmt.Errorf("%sAPP_ANDROID_CERT_DIGESTS is set, but %sAPP_BUNDLES names no Android app: add "+
				"android:<applicationId> to it, or leave the digests empty", Prefix, Prefix)
		}
		c.appLinks.Android = true
	}
	if strings.TrimSpace(c.Store.URIFile) == "" {
		return fmt.Errorf("%sMONGO_URI_FILE is empty", Prefix)
	}
	return nil
}

// appSetting is an app-link setting as written: unset or blank is def (the official app's value), core.AppLinkOff is
// none (""), anything else is checked by the caller. Compose passes an unset setting as "", so unset and blank must
// mean the same.
func appSetting(s, def string) string {
	switch s = strings.TrimSpace(s); s {
	case "":
		return def
	case core.AppLinkOff:
		return ""
	}
	return s
}

// parsePrefixes reads a comma-separated list of CIDRs and bare addresses (a /32 or /128). Blank is an empty list.
func parsePrefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, raw := range strings.Split(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			a, aerr := netip.ParseAddr(raw)
			if aerr != nil {
				return nil, fmt.Errorf("has %q, which is not a CIDR (e.g. 10.230.0.0/24) or an address", raw)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		// 4in6 prefixes would never match: the peer address is unmapped first.
		if p.Addr().Is4In6() {
			return nil, fmt.Errorf("has %q: write IPv4 ranges as IPv4", raw)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// checkPublicURL returns the origin of raw: lower case, no path, no trailing slash.
func checkPublicURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	bad := func(why string) error {
		return fmt.Errorf("%sPUBLIC_URL %q %s (want e.g. https://hub.example.com)", Prefix, raw, why)
	}
	switch {
	case err != nil || u.Host == "" || u.Opaque != "":
		return "", bad("is not a URL")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		return "", bad("must be an origin only, without a path, query or credentials")
	case u.Scheme == "https":
	case u.Scheme == "http" && isLocalhost(u.Hostname()):
	default:
		return "", bad("must use https")
	}
	if net.ParseIP(u.Hostname()) != nil && !isLocalhost(u.Hostname()) {
		return "", bad("must name a host, not an IP address (passkeys bind to a domain)")
	}
	// The apps seal to this string byte for byte (a bundle's hub, a confirmation's hub): the one origin a browser or
	// the app writes for the site, which leaves its default port out.
	if p := u.Port(); p == "443" && u.Scheme == "https" || p == "80" && u.Scheme == "http" {
		return "", bad("must leave out the default port of its scheme")
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func isLocalhost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// Site is the hub's core.Site; the WebAuthn relying party is the public URL's host.
func (c Config) Site() core.Site {
	u, _ := url.Parse(c.PublicURL) // checked by Load
	return core.Site{PublicURL: c.PublicURL, RPID: strings.ToLower(u.Hostname()), ClientIP: core.ClientIPMode(c.ClientIP)}
}

// Host is the public URL's host name: the tunnel's hostname.
func (c Config) Host() string { return c.Site().RPID }

// HTTP is httpx.Config: the listener and the peer rules.
func (c Config) HTTP() httpx.Config {
	return httpx.Config{Listen: c.Listen, TrustedProxies: c.trusted, ModulePool: c.modulePool}
}

// Level is the log level.
func (c Config) Level() zapcore.Level { return c.level }

// NativeApps are the native apps FH_NATIVE_APPS declares, none by default.
func (c Config) NativeApps() core.NativeApps { return c.apps }

// AppLinks are the iPhone app's links: the official app's scheme and name by default.
func (c Config) AppLinks() core.AppLinks { return c.appLinks }

// AppConnect says whether the hub offers app connect (FH_APP_CONNECT): the zero value is on.
type AppConnect struct {
	Off bool
}

// AppConnect is FH_APP_CONNECT, which the gatekeeper's auth takes.
func (c Config) AppConnect() AppConnect { return AppConnect{Off: c.appConnectOff} }

// AndroidApp is the Android app the hub serves: the applicationId of FH_APP_BUNDLES and FH_APP_ANDROID_CERT_DIGESTS;
// none (the zero value) unless both are set.
func (c Config) AndroidApp() core.AndroidApp { return c.android }

// Notify is the push setting of the notification service: FH_PUSH_RELAY, FH_APP_BUNDLES and FH_PUSH_RELAY_ANDROID.
func (c Config) Notify() notify.Config { return c.push }

// Identity is identity.Config: the keys live in <DataDir>/keys.
func (c Config) Identity() identity.Config { return identity.Config{DataDir: c.DataDir} }

// AdminSock is where the admin socket of `hub admin …` listens.
type AdminSock struct {
	Path string
}

// AdminSock is the admin socket: <DataDir>/admin.sock unless FH_ADMIN_SOCKET names another.
func (c Config) AdminSock() AdminSock {
	return AdminSock{Path: adminSocket(c.DataDir, c.AdminSocket)}
}

// Deployer is deployclient.Config.
func (c Config) Deployer() deployclient.Config { return deployclient.Config{Socket: c.DeployerSocket} }

// adminSocket is socket when set, else <dataDir>/admin.sock.
func adminSocket(dataDir, socket string) string {
	if socket != "" {
		return socket
	}
	return filepath.Join(dataDir, AdminSocketName)
}

// AdminSocketFromEnv is the admin socket of `hub admin …`, which needs only FH_DATA_DIR and FH_ADMIN_SOCKET: the CLI
// runs next to the hub, in its container, where the full config may be beside the point.
func AdminSocketFromEnv(environ map[string]string) (string, error) {
	var c struct {
		DataDir     string `env:"DATA_DIR" envDefault:"/data"`
		AdminSocket string `env:"ADMIN_SOCKET"`
	}
	opts := env.Options{Prefix: Prefix}
	if environ != nil {
		opts.Environment = environ
	}
	if err := env.ParseWithOptions(&c, opts); err != nil {
		return "", fmt.Errorf("config: %w", err)
	}
	p := adminSocket(c.DataDir, c.AdminSocket)
	if !filepath.IsAbs(p) {
		return "", errors.New("config: " + Prefix + "DATA_DIR and " + Prefix + "ADMIN_SOCKET must be absolute paths")
	}
	return p, nil
}
