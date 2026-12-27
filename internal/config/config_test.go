package config

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/notify"
)

func base() map[string]string {
	return map[string]string{
		"FH_PUBLIC_URL":     "https://Hub.Example.com/",
		"FH_MONGO_URI_FILE": "/data/mongo.uri",
	}
}

func with(kv ...string) map[string]string {
	m := base()
	for i := 0; i+1 < len(kv); i += 2 {
		k, v := kv[i], kv[i+1]
		if v == "<unset>" {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	return m
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(base())
	require.NoError(t, err)
	assert.Equal(t, core.Site{PublicURL: "https://hub.example.com", RPID: "hub.example.com",
		ClientIP: core.ClientIPCloudflare}, c.Site())
	assert.Equal(t, "hub.example.com", c.Host())
	assert.Equal(t, ":8080", c.Listen)
	assert.Equal(t, "/data/keys", c.Identity().KeysDir())
	assert.Equal(t, "/data/admin.sock", c.AdminSock().Path)
	assert.Equal(t, deployapi.DefaultSocket, c.Deployer().Socket)
	assert.Equal(t, "/etc/cloudflared", c.TunnelDir)
	assert.Equal(t, "http://fh-hub:8080", c.TunnelService)
	assert.Equal(t, zapcore.InfoLevel, c.Level())
	assert.Equal(t, "/data/mongo.uri", c.Store.URIFile)
	assert.Equal(t, "familyhub", c.Store.Database)
	assert.Equal(t, 10*time.Second, c.Store.ConnectTimeout)
	assert.Empty(t, c.NativeApps(), "no native app by default")
}

func TestNativeApps(t *testing.T) {
	c, err := Load(with("FH_NATIVE_APPS", "desk:Desk:8700:com.example.desk; notes:Notes"))
	require.NoError(t, err)
	assert.Equal(t, core.NativeApps{
		{ID: "desk", Name: "Desk", Ports: []int{8700}, Schemes: []string{"com.example.desk"}},
		{ID: "notes", Name: "Notes"},
	}, c.NativeApps())

	_, err = Load(with("FH_NATIVE_APPS", "desk"))
	require.ErrorContains(t, err, `FH_NATIVE_APPS has "desk", which is not <id>:<name>`)
	_, err = Load(with("FH_NATIVE_APPS", "desk:Desk:99999"))
	require.ErrorContains(t, err, `FH_NATIVE_APPS has the port "99999"`)
}

func TestAppLinks(t *testing.T) {
	official := core.AppLinks{Scheme: "familyhub", Name: "Family Hub AI"}
	c, err := Load(base())
	require.NoError(t, err)
	assert.Equal(t, official, c.AppLinks(), "the official app by default")

	// Compose passes an unset setting as "": blank is the default too.
	c, err = Load(with("FH_APP_SCHEME", "", "FH_APP_STORE_URL", " ", "FH_APP_NAME", ""))
	require.NoError(t, err)
	assert.Equal(t, official, c.AppLinks(), "blank is the default")

	// off sets none: the app is off.
	c, err = Load(with("FH_APP_SCHEME", "off", "FH_APP_STORE_URL", "off", "FH_APP_NAME", " off "))
	require.NoError(t, err)
	assert.Equal(t, core.AppLinks{}, c.AppLinks(), "off sets none")
	c, err = Load(with("FH_APP_SCHEME", "off"))
	require.NoError(t, err)
	assert.Equal(t, core.AppLinks{Name: "Family Hub AI"}, c.AppLinks(), "the scheme off alone")
	c, err = Load(with("FH_APP_NAME", "off"))
	require.NoError(t, err)
	assert.Equal(t, core.AppLinks{Scheme: "familyhub"}, c.AppLinks(), "the name off alone")

	c, err = Load(with(
		"FH_APPLE_APP_IDS", "ABCDE12345.com.example.familyhub, Z9Y8X7W6V5.com.example.familyhub",
		"FH_APP_SCHEME", " familyhub ",
		"FH_APP_STORE_URL", "https://apps.apple.com/app/id1234567890",
		"FH_APP_NAME", " Family Hub AI ",
	))
	require.NoError(t, err)
	assert.Equal(t, core.AppLinks{
		AppleAppIDs: []string{"ABCDE12345.com.example.familyhub", "Z9Y8X7W6V5.com.example.familyhub"},
		Scheme:      "familyhub",
		AppStoreURL: "https://apps.apple.com/app/id1234567890",
		Name:        "Family Hub AI",
	}, c.AppLinks())

	// An app of the operator's own.
	c, err = Load(with("FH_APP_SCHEME", "com.example.hub", "FH_APP_NAME", "Example Hub"))
	require.NoError(t, err)
	assert.Equal(t, core.AppLinks{Scheme: "com.example.hub", Name: "Example Hub"}, c.AppLinks())

	for _, tt := range []struct{ key, value, want string }{
		{"FH_APP_SCHEME", "OFF", `FH_APP_SCHEME "OFF" is not a URI scheme`},
		{"FH_APP_SCHEME", "off://", `FH_APP_SCHEME "off://" is not a URI scheme`},
		{"FH_APPLE_APP_IDS", "com.example.familyhub", `FH_APPLE_APP_IDS has "com.example.familyhub", which is not <TEAMID>.<bundle id>`},
		{"FH_APP_SCHEME", "familyhub://", `FH_APP_SCHEME "familyhub://" is not a URI scheme`},
		{"FH_APP_SCHEME", "https", `FH_APP_SCHEME "https" is a scheme the browser or the system handles itself`},
		{"FH_APP_NAME", "Hub/App", `FH_APP_NAME "Hub/App" has one of / : @ < >`},
		{"FH_APP_NAME", strings.Repeat("a", 41), `FH_APP_NAME is longer than 40 characters`},
		{"FH_APP_STORE_URL", "https://example.com/app/id1", `FH_APP_STORE_URL "https://example.com/app/id1" is not an App Store URL`},
	} {
		_, err := Load(with(tt.key, tt.value))
		require.ErrorContains(t, err, tt.want, tt.key)
	}
}

// TestAndroidApp: the hub serves an Android app only with its applicationId in FH_APP_BUNDLES and its signing
// digests in FH_APP_ANDROID_CERT_DIGESTS; the applicationId alone is PR #14's device registration, nothing more.
func TestAndroidApp(t *testing.T) {
	const digest = "CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB"
	const bundles = "ios:com.devxpro.familyhub,android:org.example.familyapp"

	c, err := Load(base())
	require.NoError(t, err)
	assert.Equal(t, core.AndroidApp{}, c.AndroidApp(), "none by default")
	c, err = Load(with("FH_APP_BUNDLES", bundles))
	require.NoError(t, err)
	assert.Equal(t, core.AndroidApp{}, c.AndroidApp(), "the applicationId alone serves no app")
	c, err = Load(with("FH_APP_BUNDLES", bundles, "FH_APP_ANDROID_CERT_DIGESTS", " "))
	require.NoError(t, err)
	assert.Equal(t, core.AndroidApp{}, c.AndroidApp(), "blank digests are none")

	c, err = Load(with("FH_APP_BUNDLES", bundles,
		"FH_APP_ANDROID_CERT_DIGESTS", "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"))
	require.NoError(t, err)
	assert.Equal(t, core.AndroidApp{Package: "org.example.familyapp", CertDigests: []string{digest}}, c.AndroidApp())
	assert.True(t, c.AndroidApp().On())
	assert.Equal(t, core.AppLinks{Scheme: "familyhub", Name: "Family Hub AI", Android: true}, c.AppLinks(),
		"the web offers the app on Android too")
	c, err = Load(with("FH_APP_BUNDLES", bundles, "FH_PUSH_RELAY", "off", "FH_APP_ANDROID_CERT_DIGESTS", digest))
	require.NoError(t, err)
	assert.True(t, c.AndroidApp().On(), "app connect does not need pushes")
	c, err = Load(with("FH_APP_BUNDLES", bundles, "FH_APP_CONNECT", "off", "FH_APP_ANDROID_CERT_DIGESTS", digest))
	require.NoError(t, err)
	assert.True(t, c.AndroidApp().On(), "the asset links stay with app connect off")
	assert.Empty(t, c.AppLinks().Scheme, "but no scheme, so the web offers no app")

	_, err = Load(with("FH_APP_ANDROID_CERT_DIGESTS", digest))
	require.ErrorContains(t, err, "FH_APP_ANDROID_CERT_DIGESTS is set, but FH_APP_BUNDLES names no Android app")
	_, err = Load(with("FH_APP_BUNDLES", bundles, "FH_APP_ANDROID_CERT_DIGESTS", "ca:97"))
	require.ErrorContains(t, err, `FH_APP_ANDROID_CERT_DIGESTS has "ca:97", which is not a SHA-256 certificate digest`)
}

func prefixes(cidrs ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

func TestPeerRules(t *testing.T) {
	c, err := Load(base())
	require.NoError(t, err)
	assert.Equal(t, prefixes(DefaultEdgeSubnet), c.HTTP().TrustedProxies)
	assert.Equal(t, prefixes(DefaultModulePool), c.HTTP().ModulePool)
	assert.Equal(t, ":8080", c.HTTP().Listen)

	c, err = Load(with("FH_TRUSTED_PROXIES", " 172.29.0.0/24 , 192.0.2.7,fd00::1/64 ", "FH_MODULE_POOL", "10.99.5.9/16, 10.100.0.0/16"))
	require.NoError(t, err)
	assert.Equal(t, prefixes("172.29.0.0/24", "192.0.2.7/32", "fd00::/64"), c.HTTP().TrustedProxies)
	assert.Equal(t, prefixes("10.99.0.0/16", "10.100.0.0/16"), c.HTTP().ModulePool, "masked")

	c, err = Load(with("FH_TRUSTED_PROXIES", "", "FH_MODULE_POOL", ""))
	require.NoError(t, err)
	assert.Equal(t, prefixes(DefaultEdgeSubnet), c.HTTP().TrustedProxies, "empty is the default")
	assert.Equal(t, prefixes(DefaultModulePool), c.HTTP().ModulePool)
}

func TestPeerRulesRefuse(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"trusted garbage", with("FH_TRUSTED_PROXIES", "10.230.0.0/24,edge"), "FH_TRUSTED_PROXIES has \"edge\""},
		{"trusted bad mask", with("FH_TRUSTED_PROXIES", "10.230.0.0/33"), "FH_TRUSTED_PROXIES"},
		{"trusted 4in6", with("FH_TRUSTED_PROXIES", "::ffff:10.230.0.0/120"), "write IPv4 ranges as IPv4"},
		{"pool garbage", with("FH_MODULE_POOL", "pool"), "FH_MODULE_POOL has \"pool\""},
		{"trusted inside the pool", with("FH_TRUSTED_PROXIES", "10.231.4.0/24"), "overlaps FH_MODULE_POOL"},
		{"pool inside trusted", with("FH_TRUSTED_PROXIES", "10.0.0.0/8"), "overlaps FH_MODULE_POOL"},
		{"one address of the pool", with("FH_TRUSTED_PROXIES", "10.231.0.9"), "overlaps FH_MODULE_POOL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.env)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestLoadOverrides(t *testing.T) {
	c, err := Load(with("FH_LISTEN", "127.0.0.1:9000", "FH_DATA_DIR", "/srv/hub", "FH_CLIENT_IP", "x-forwarded-for",
		"FH_LOG_LEVEL", "debug", "FH_MONGO_DATABASE", "other", "FH_PUBLIC_URL", "http://localhost:8443"))
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:8443", c.PublicURL)
	assert.Equal(t, "localhost", c.Site().RPID)
	assert.Equal(t, core.ClientIPForwarded, c.Site().ClientIP)
	assert.Equal(t, "/srv/hub/admin.sock", c.AdminSock().Path)
	assert.Equal(t, zapcore.DebugLevel, c.Level())
	assert.Equal(t, "other", c.Store.Database)
	assert.Empty(t, c.Edge, "unknown outside the stack")

	// The stack's compose files name the edge.
	for _, edge := range []string{EdgeTunnel, EdgeProxy, EdgeCaddy} {
		c, err := Load(with("FH_EDGE", edge))
		require.NoError(t, err, edge)
		assert.Equal(t, edge, c.Edge)
	}
}

// TestSiteIsValid pins that every site Load accepts passes the gatekeeper's core.Site.Validate, which its
// constructors (auth, oauth, people, mcpguard) run since v0.2: each client address mode and each public URL form.
func TestSiteIsValid(t *testing.T) {
	urls := []string{"https://hub.example.com", "https://Hub.Example.com/", "https://hub.example.com:8443",
		"http://localhost:8443", "http://127.0.0.1:8443", "http://[::1]:8443"}
	for _, mode := range []core.ClientIPMode{core.ClientIPCloudflare, core.ClientIPForwarded, core.ClientIPRemote} {
		for _, u := range urls {
			c, err := Load(with("FH_CLIENT_IP", string(mode), "FH_PUBLIC_URL", u))
			require.NoError(t, err, "%s %s", mode, u)
			assert.NoError(t, c.Site().Validate(), "%s %s", mode, u)
		}
	}
}

func TestLoadRefuses(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no public url", with("FH_PUBLIC_URL", "<unset>"), "FH_PUBLIC_URL"},
		{"http", with("FH_PUBLIC_URL", "http://hub.example.com"), "must use https"},
		{"path", with("FH_PUBLIC_URL", "https://hub.example.com/hub"), "origin only"},
		{"query", with("FH_PUBLIC_URL", "https://hub.example.com?x=1"), "origin only"},
		{"user", with("FH_PUBLIC_URL", "https://a:b@hub.example.com"), "origin only"},
		{"not a url", with("FH_PUBLIC_URL", "hub.example.com"), "not a URL"},
		{"ip", with("FH_PUBLIC_URL", "https://192.0.2.1"), "not an IP"},
		{"default port", with("FH_PUBLIC_URL", "https://hub.example.com:443"), "default port"},
		{"no mongo file", with("FH_MONGO_URI_FILE", "<unset>"), "FH_MONGO_URI_FILE"},
		{"blank mongo file", with("FH_MONGO_URI_FILE", "  "), "FH_MONGO_URI_FILE"},
		{"listen", with("FH_LISTEN", "8080"), "FH_LISTEN"},
		{"data dir", with("FH_DATA_DIR", "data"), "FH_DATA_DIR"},
		{"deployer socket", with("FH_DEPLOYER_SOCKET", "run/d.sock"), "FH_DEPLOYER_SOCKET"},
		{"tunnel dir", with("FH_TUNNEL_DIR", "tunnel"), "FH_TUNNEL_DIR"},
		{"tunnel service", with("FH_TUNNEL_SERVICE", "https://fh-hub:8080"), "FH_TUNNEL_SERVICE"},
		{"client ip", with("FH_CLIENT_IP", "cf"), "FH_CLIENT_IP"},
		{"edge", with("FH_EDGE", "nginx"), "FH_EDGE"},
		{"log level", with("FH_LOG_LEVEL", "loud"), "FH_LOG_LEVEL"},
		{"mongo timeout", with("FH_MONGO_OP_TIMEOUT", "soon"), "OpTimeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.env)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.Contains(t, err.Error(), "config:")
		})
	}
}

func TestAdminSocketFromEnv(t *testing.T) {
	p, err := AdminSocketFromEnv(map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, "/data/admin.sock", p)
	p, err = AdminSocketFromEnv(map[string]string{"FH_DATA_DIR": "/x"})
	require.NoError(t, err)
	assert.Equal(t, "/x/admin.sock", p)
	_, err = AdminSocketFromEnv(map[string]string{"FH_DATA_DIR": "x"})
	require.Error(t, err)
}

func TestAdminSocketOverride(t *testing.T) {
	c, err := Load(with("FH_ADMIN_SOCKET", "/tmp/admin.sock"))
	require.NoError(t, err)
	assert.Equal(t, "/tmp/admin.sock", c.AdminSock().Path)
	_, err = Load(with("FH_ADMIN_SOCKET", "admin.sock"))
	require.ErrorContains(t, err, "FH_ADMIN_SOCKET")
	p, err := AdminSocketFromEnv(map[string]string{"FH_ADMIN_SOCKET": "/tmp/a.sock"})
	require.NoError(t, err)
	assert.Equal(t, "/tmp/a.sock", p)
}

func TestAppConnect(t *testing.T) {
	c, err := Load(base())
	require.NoError(t, err)
	assert.False(t, c.AppConnect().Off, "app connect is on by default")
	assert.Equal(t, "familyhub", c.AppLinks().Scheme)

	// Compose passes an unset setting as "": blank is on too.
	for _, v := range []string{"", " ", "on", " on "} {
		c, err = Load(with("FH_APP_CONNECT", v))
		require.NoError(t, err, v)
		assert.False(t, c.AppConnect().Off, v)
		assert.Equal(t, "familyhub", c.AppLinks().Scheme, v)
	}

	// Off: no app connect, and no scheme, so /connect-app says that no app is set up. The rest of the links stay.
	c, err = Load(with("FH_APP_CONNECT", "off", "FH_APP_STORE_URL", "https://apps.apple.com/app/id1234567890"))
	require.NoError(t, err)
	assert.True(t, c.AppConnect().Off)
	assert.Equal(t, core.AppLinks{AppStoreURL: "https://apps.apple.com/app/id1234567890", Name: "Family Hub AI"},
		c.AppLinks())

	for _, bad := range []string{"1", "true", "ON", "Off", "no"} {
		_, err := Load(with("FH_APP_CONNECT", bad))
		require.ErrorContains(t, err, "FH_APP_CONNECT must be on or off", bad)
	}
}

func TestPush(t *testing.T) {
	c, err := Load(base())
	require.NoError(t, err)
	assert.Equal(t, notify.Config{Relay: "https://push.devxpro.net", Bundles: map[string]string{
		"ios": "com.devxpro.familyhub", "watchos": "com.devxpro.familyhub.watchkitapp"}}, c.Notify())
	assert.True(t, c.Notify().On())

	c, err = Load(with("FH_PUSH_RELAY", "off"))
	require.NoError(t, err)
	assert.False(t, c.Notify().On())
	c, err = Load(with("FH_PUSH_RELAY", "https://push.example.com/", "FH_APP_BUNDLES", "ios:com.example.app"))
	require.NoError(t, err)
	assert.Equal(t, notify.Config{Relay: "https://push.example.com", Bundles: map[string]string{
		"ios": "com.example.app"}}, c.Notify())
	// An Android app is served only when FH_APP_BUNDLES names it; no default does.
	c, err = Load(with("FH_APP_BUNDLES", "ios:com.devxpro.familyhub,android:com.example.family_hub"))
	require.NoError(t, err)
	assert.Equal(t, notify.Config{Relay: "https://push.devxpro.net", Bundles: map[string]string{
		"ios": "com.devxpro.familyhub", "android": "com.example.family_hub"}}, c.Notify())

	// An Android app's pushes may go through a relay of their own (its Firebase project's).
	c, err = Load(with("FH_PUSH_RELAY_ANDROID", "https://fcm.example.org/"))
	require.NoError(t, err)
	assert.Equal(t, "https://fcm.example.org", c.Notify().RelayFor(notify.PlatformAndroid))
	assert.Equal(t, "https://push.devxpro.net", c.Notify().RelayFor(notify.PlatformIOS))
	_, err = Load(with("FH_PUSH_RELAY", "off", "FH_PUSH_RELAY_ANDROID", "https://fcm.example.org"))
	assert.ErrorContains(t, err, "FH_PUSH_RELAY_ANDROID", "pushes off")

	for env, want := range map[string]string{
		"FH_PUSH_RELAY_ANDROID=http://fcm.example.org": "FH_PUSH_RELAY_ANDROID",
		"FH_PUSH_RELAY=http://push.example.com":        "FH_PUSH_RELAY",
		"FH_PUSH_RELAY=https://u:p@push.example.com":   "FH_PUSH_RELAY",
		"FH_PUSH_RELAY=https://example.com/push":       "without a path",
		"FH_APP_BUNDLES=windows:com.example.app":       "FH_APP_BUNDLES",
		"FH_APP_BUNDLES=android:com.example-app.x":     "applicationId",
		"FH_APP_BUNDLES=android:example":               "applicationId",
		"FH_APP_BUNDLES=android:a.b,android:c.d":       "twice",
		"FH_APP_BUNDLES=ios:a.b,ios:c.d":               "twice",
		"FH_APP_BUNDLES=ios:not a bundle":              "reverse-DNS",
		"FH_APP_BUNDLES= ":                             "is empty",
	} {
		k, v, _ := strings.Cut(env, "=")
		_, err := Load(with(k, v))
		assert.ErrorContains(t, err, want, env)
	}
}
