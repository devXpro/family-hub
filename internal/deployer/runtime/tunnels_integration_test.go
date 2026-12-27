//go:build integration

package runtime

// The tunnels on a local Docker (on a Mac, Docker Desktop's Linux VM, whose kernel has WireGuard built in): the
// runtime and its real tunnel daemon against fake home routers.
//   - A home is a privileged container on a "wan" network with WireGuard on wg0 and, in namespaces of its own, a
//     target behind it, "the internet behind the home" (203.0.113.80, which sees the home's address), reached over a
//     1500-byte link whose ICMP "fragmentation needed" the home never sends (a path MTU black hole), and a home LAN
//     server (192.168.77.10). Nothing of a home is a network of the VM, so only a tunnel reaches them.
//   - A target only the direct way reaches: a namespace of the VM behind a veth (192.0.2.80), which sees the VM's
//     address.
//   - Two probe modules: A with the kill switch on and LAN off, B with the kill switch off and LAN on.

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest"
	"go.uber.org/zap/zaptest/observer"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

const (
	wanNet     = "198.51.100.0/24"
	wanNet6    = "fd00:51::/64" // TestIntegrationTunnels' wan is IPv6 too: the guard's IPv6 proof
	wanGW6     = "fd00:51::1"   // the VM's address on it
	home1IP    = "198.51.100.2"
	home1Moved = "198.51.100.12"
	home2IP    = "198.51.100.3"
	farIP      = "203.0.113.80" // behind each home
	lanIP      = "192.168.77.10"
	directIP   = "192.0.2.80"
	directGW   = "192.0.2.1" // the VM's side of the direct target's veth: what the target sees of direct traffic
	far1GW     = "203.0.113.1"
	far2GW     = "203.0.113.2"
	familyID   = "f-0123456789abcdef"
)

const (
	// homePort is the home router's own service on every address it has (its web interface, say).
	homePort = "8081"
	// home2Pub is the second home's public address in TestIntegrationWorkerTunnels: on its loopback, and routed by the
	// VM through its address on the wan network. The wan is a network of Docker's, which the tunnels exclude, so only
	// an address outside it is reached through a tunnel, as a home's public address on the internet is.
	home2Pub = "203.0.113.200"
)

// homeScript is a home router: WireGuard for one peer (PEER_IP), masquerading the tunnel to what is behind it, a
// service of its own on every address it has (homePort), and in namespaces of its own the target behind the home
// (its gateway FAR_GW) and the home LAN server. It drops every ICMP "fragmentation needed" it would send, so a
// segment too big for its tunnel is lost on the way to the far end.
const homeScript = `set -euo pipefail
ip link add wg0 type wireguard
args=(listen-port 51820 private-key /keys/home.key peer "$(cat /keys/peer.pub)" allowed-ips "$PEER_IP/32")
if [ -f /keys/psk ]; then args+=(preshared-key /keys/psk); fi
wg set wg0 "${args[@]}"
ip addr add 10.5.5.1/24 dev wg0
ip link set wg0 mtu 1420 up
ip route del default 2>/dev/null || true
sysctl -qw net.ipv4.ip_forward=1
iptables -t nat -A POSTROUTING -s 10.5.5.0/24 ! -o wg0 -j MASQUERADE
iptables -A OUTPUT -p icmp --icmp-type fragmentation-needed -j DROP
ip netns add far
ip link add far0 type veth peer name far1
ip link set far1 netns far
ip addr add "$FAR_GW/24" dev far0
ip link set far0 up
ip netns exec far ip addr add ` + farIP + `/24 dev far1
ip netns exec far ip link set far1 up
ip netns exec far ip link set lo up
ip netns exec far ip route add default via "$FAR_GW"
ip netns add lan
ip link add lan0 type veth peer name lan1
ip link set lan1 netns lan
ip addr add 192.168.77.1/24 dev lan0
ip link set lan0 up
ip netns exec lan ip addr add ` + lanIP + `/24 dev lan1
ip netns exec lan ip link set lan1 up
ip netns exec lan ip link set lo up
ip netns exec lan ip route add default via 192.168.77.1
ip netns exec lan /probe serve ` + lanIP + `:8080 --version lan &
ip netns exec far /probe serve ` + farIP + `:8080 --version far &
/probe serve :` + homePort + ` --version home &
wait # PID 1 stays in the home's own namespace, where docker exec runs`

// directScript is the target only the direct way reaches: a namespace of the VM behind a veth.
const directScript = `set -e
ip netns add fht42dir
ip link add fht42d0 type veth peer name fht42d1
ip link set fht42d1 netns fht42dir
ip addr add ` + directGW + `/24 dev fht42d0
ip link set fht42d0 up
ip netns exec fht42dir ip addr add ` + directIP + `/24 dev fht42d1
ip netns exec fht42dir ip link set fht42d1 up
ip netns exec fht42dir ip link set lo up
ip netns exec fht42dir ip route add default via ` + directGW + `
exec ip netns exec fht42dir /probe serve ` + directIP + `:8080 --version direct`

// tunnelState prints what the tunnels leave on the host (the VM): links, rules, routes and chains. Without tunnels
// it prints nothing but the markers.
const tunnelState = `echo "#links"; ip -o link show | grep -o 'fhwg-[0-9]*' || true
echo "#rules"; ip rule show | grep -E 'proto 70|^9[0-2][0-9][0-9]:' || true
echo "#routes"; ip route show table all | grep -E 'table 470[0-9][0-9]' || true
for t in filter mangle nat raw; do echo "#$t"; iptables-save -t $t 2>/dev/null | grep FAMILY-HUB-TUN || true; done
echo "#raw6"; ip6tables-save -t raw 2>/dev/null | grep FAMILY-HUB-TUN || true`

// tunnelWipe removes what the tunnels leave on the host, as a reboot would.
const tunnelWipe = `for l in $(ip -o link show | grep -o 'fhwg-[0-9]*' | sort -u); do ip link del "$l"; done
for p in 9000 9100 9200; do while ip rule del priority $p 2>/dev/null; do :; done; done
for n in $(seq 47001 47064); do ip route flush table $n 2>/dev/null || true; done
for t in mangle nat raw; do
  for h in PREROUTING POSTROUTING OUTPUT; do while iptables -t $t -D $h -j FAMILY-HUB-TUN 2>/dev/null; do :; done; done
  iptables -t $t -F FAMILY-HUB-TUN 2>/dev/null || true; iptables -t $t -X FAMILY-HUB-TUN 2>/dev/null || true
done
while ip6tables -t raw -D OUTPUT -j FAMILY-HUB-TUN 2>/dev/null; do :; done
ip6tables -t raw -F FAMILY-HUB-TUN 2>/dev/null || true; ip6tables -t raw -X FAMILY-HUB-TUN 2>/dev/null || true
fh-firewall remove >/dev/null
true`

var (
	tunImagesOnce sync.Once
	tunImage      string // the deployer's helpers' image as the stack has it: fh-firewall and fh-tunnel
	homeImage     string // the tool image with wireguard-tools
	tunImagesErr  error
)

// tunnelImages builds the images of the tunnel tests, once per run: every test of the run that needs them takes the
// same ones, and runMain removes them with the run's other images.
func tunnelImages(t *testing.T) (string, string) {
	t.Helper()
	tunImagesOnce.Do(func() {
		suffix := randHex(4)
		tunImage, homeImage = "fh-t42-tun:"+suffix, "fh-t42-home:"+suffix
		dir := filepath.Join(workDir, "tun-"+suffix)
		if tunImagesErr = os.MkdirAll(dir, 0o750); tunImagesErr != nil {
			return
		}
		bin, err := os.ReadFile(tunnelBin) //nolint:gosec // G304: the test's own build
		if err != nil {
			tunImagesErr = err
			return
		}
		if tunImagesErr = os.WriteFile(filepath.Join(dir, "fh-tunnel"), bin, 0o755); tunImagesErr != nil { //nolint:gosec // G306: an executable
			return
		}
		df := "FROM " + fwImage + "\nCOPY fh-tunnel " + TunnelCommand + "\n"
		if tunImagesErr = os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o600); tunImagesErr != nil {
			return
		}
		if out, err := dockerCLI("build", "-q", "-t", tunImage, dir); err != nil {
			tunImagesErr = err
			t.Log(out)
			return
		}
		home := filepath.Join(workDir, "home-"+suffix)
		if tunImagesErr = os.MkdirAll(home, 0o750); tunImagesErr != nil {
			return
		}
		df = "FROM " + toolImage + "\nRUN apk add --no-cache wireguard-tools-wg\n"
		if os.Getenv(toolBaseEnv) != "" {
			df = "FROM " + toolImage + "\n" // the tool's base has wireguard-tools already
		}
		if tunImagesErr = os.WriteFile(filepath.Join(home, "Dockerfile"), []byte(df), 0o600); tunImagesErr != nil {
			return
		}
		if out, err := dockerCLI("build", "-q", "-t", homeImage, home); err != nil {
			tunImagesErr = err
			t.Log(out)
		}
	})
	require.NoError(t, tunImagesErr)
	return tunImage, homeImage
}

// tunnelFixture is the tunnel test's world on top of an env.
type tunnelFixture struct {
	*env
	dns      *resolver
	opts     TunnelOptions
	keys     string // the homes' key files, by home
	hubKey   wgtypes.Key
	famKey   wgtypes.Key
	psk      wgtypes.Key
	home1Key wgtypes.Key
	home2Key wgtypes.Key
	wan      string
}

func key(t *testing.T) wgtypes.Key {
	t.Helper()
	k, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	return k
}

// unclampedKey is a private key that is not clamped, as a family's profile may carry one (crypto/ecdh's X25519 keys,
// which the local stack's home router writes, are the raw scalar). The kernel keeps it clamped: the same key.
func unclampedKey(t *testing.T) wgtypes.Key {
	t.Helper()
	k := key(t)
	k[0] |= 7
	return k
}

// appliedAt is when the daemon last built tunnel id, from its status.
func (f *tunnelFixture) appliedAt(id string) time.Time {
	f.t.Helper()
	var st tunnel.DaemonStatus
	require.NoError(f.t, tunnel.ReadJSON(filepath.Join(f.stack, dirTunnel, tunnel.StatusFile), &st))
	for _, l := range st.Tunnels {
		if l.ID == id {
			return l.AppliedAt
		}
	}
	f.t.Fatalf("no tunnel %s in the daemon's status", id)
	return time.Time{}
}

// useTunnels gives the env a runtime with tunnel options: the test's image, short rounds, the fake resolver.
func (f *tunnelFixture) useTunnels(opts TunnelOptions) {
	f.t.Helper()
	if f.rt != nil {
		f.rt.Close()
	}
	cfg := f.h.cfg
	cfg.Tunnels = opts
	core, logs := observer.New(zapcore.InfoLevel)
	log := zap.New(zapcore.NewTee(zaptest.NewLogger(f.t).Core(), core))
	h, err := NewHost(cfg, dockerAPI, log)
	require.NoError(f.t, err)
	f.h, f.rt, f.logs = h, New(h, log), logs
}

// home starts a home router container for one of our tunnels.
func (f *tunnelFixture) home(name, ip string, homeKey wgtypes.Key, peer wgtypes.Key, peerIP, farGW string, psk *wgtypes.Key) string {
	f.t.Helper()
	dir := filepath.Join(f.keys, name)
	require.NoError(f.t, os.MkdirAll(dir, 0o700))
	require.NoError(f.t, os.WriteFile(filepath.Join(dir, "home.key"), []byte(homeKey.String()+"\n"), 0o600))
	require.NoError(f.t, os.WriteFile(filepath.Join(dir, "peer.pub"), []byte(peer.PublicKey().String()+"\n"), 0o600))
	if psk != nil {
		require.NoError(f.t, os.WriteFile(filepath.Join(dir, "psk"), []byte(psk.String()+"\n"), 0o600))
	}
	full := "fh-t42-" + name + "-" + f.tag
	_, homeImg := tunnelImages(f.t)
	f.cli("run", "-d", "--name", full, "--label", testLabel+"="+f.tag, "--privileged", "--network", f.wan, "--ip", ip,
		"-e", "PEER_IP="+peerIP, "-e", "FAR_GW="+farGW, "-v", dir+":/keys:ro", "-v", probeBin+":/probe:ro",
		"--entrypoint", "bash", homeImg, "-c", homeScript)
	require.Eventually(f.t, func() bool {
		_, ok := f.exec(full, "ip", "netns", "exec", "far", "/probe", "dial", farIP+":8080", "1s")
		return ok
	}, 30*time.Second, 200*time.Millisecond, "the home %s is up", name)
	return full
}

func (f *tunnelFixture) state(gen int64, endpoint1 string, routes ...tunnel.Route) tunnel.State {
	return tunnel.State{Generation: gen,
		Tunnels: []tunnel.Tunnel{{ID: "hub", Type: "wireguard", WireGuard: &tunnel.WireGuard{
			PrivateKey: f.hubKey.String(), Address: "10.5.5.2/32",
			Peer: tunnel.Peer{PublicKey: f.home1Key.PublicKey().String(), PresharedKey: f.psk.String(),
				Endpoint: endpoint1, Keepalive: 5},
		}}},
		Routes: routes}
}

func (f *tunnelFixture) family() tunnel.Tunnel {
	return tunnel.Tunnel{ID: familyID, Type: "wireguard", WireGuard: &tunnel.WireGuard{
		PrivateKey: f.famKey.String(), Address: "10.5.5.3/32",
		Peer: tunnel.Peer{PublicKey: f.home2Key.PublicKey().String(), Endpoint: "home2.t42.invalid:51820", Keepalive: 5},
	}}
}

func (f *tunnelFixture) put(s tunnel.State) {
	f.t.Helper()
	_, err := f.rt.PutTunnels(f.t.Context(), s)
	require.NoError(f.t, err)
}

func (f *tunnelFixture) status() tunnel.Status { return f.rt.Tunnels(f.t.Context()) }

// waitTunnel waits until tunnel id has state.
func (f *tunnelFixture) waitTunnel(id, state string, within time.Duration) {
	f.t.Helper()
	var last tunnel.Status
	ok := assert.Eventually(f.t, func() bool {
		last = f.status()
		for _, ts := range last.Tunnels {
			if ts.ID == id {
				return ts.State == state
			}
		}
		return false
	}, within, time.Second)
	if !ok {
		raw, _ := json.Marshal(last)
		f.t.Fatalf("the tunnel %s never became %s: %s", id, state, raw)
	}
}

// waitRoutes waits until every route has its state, in order.
func (f *tunnelFixture) waitRoutes(within time.Duration, states ...string) {
	f.t.Helper()
	var last tunnel.Status
	ok := assert.Eventually(f.t, func() bool {
		last = f.status()
		if len(last.Routes) != len(states) {
			return false
		}
		for i, s := range states {
			if last.Routes[i].State != s {
				return false
			}
		}
		return true
	}, within, time.Second)
	if !ok {
		raw, _ := json.Marshal(last)
		f.t.Fatalf("the routes never became %v: %s", states, raw)
	}
}

// sees is what a target answers to container's GET of /ip: the address it sees; "" when it is not reached.
func (f *tunnelFixture) sees(container, target string) string {
	f.t.Helper()
	out, ok := f.exec(container, "/probe", "get", "http://"+target+":8080/ip", "4s")
	if !ok {
		return ""
	}
	return strings.TrimSpace(out)
}

func (f *tunnelFixture) hostState() string {
	f.t.Helper()
	out, err := hostTool(f.t.Context(), tunnelState)
	require.NoError(f.t, err, out)
	return out
}

// spoofed and spoofed6 are the addresses the second home's packets leave from in egressGuard: private ones, which no
// family's peer may have, routed by the VM to that home, as a network next to a server would be.
const (
	spoofed  = "10.77.0.9"
	spoofed6 = "fd77::9"
)

// egressGuard is SR3 L1 at the kernel, IPv4 and IPv6. A family's peer may roam the server's WireGuard socket to an
// address it may not have with one authenticated packet from a spoofed source, again right after each repair of the
// daemon's; whatever the device shows meanwhile, nothing of it leaves for that address. home is the family tunnel's
// home, up on fhwg-2; via a module container routed through that tunnel; daemon the tunnel daemon's container.
func (f *tunnelFixture) egressGuard(home, via, daemon string) {
	t, ctx := f.t, f.t.Context()
	t.Helper()
	_, homeImg := tunnelImages(t)
	wgShow := func(what string) string {
		out, err := dockerCLI("run", "--rm", "--label", testLabel+"="+f.tag, "--network", "host", "--cap-add",
			"NET_ADMIN", "--entrypoint", "wg", homeImg, "show", "fhwg-2", what)
		require.NoError(t, err, out)
		return strings.TrimSpace(out)
	}
	assert.Contains(t, wgShow("fwmark"), "0xfa000000", "the family's device is marked")
	home6 := regexp.MustCompile(`inet6 ([0-9a-f:]+)/`).FindStringSubmatch(f.cli("exec", home, "ip", "-6", "-o", "addr",
		"show", "dev", "eth0", "scope", "global"))
	require.NotNil(t, home6, "the home has an IPv6 address on the wan")
	port := wgShow("listen-port")

	for _, c := range []struct {
		xt, rule, to, endpoint, route, unroute, setup string
	}{
		{
			// The home's packets leave from the spoofed address: SNAT on a new listen port, so they are a new flow.
			xt: "iptables", rule: "-A FAMILY-HUB-TUN -d 10.0.0.0/8 -m mark --mark 0xfa000000 -j DROP", to: spoofed,
			endpoint: spoofed + ":51821", route: "ip route replace " + spoofed + "/32 via " + home2IP,
			unroute: "ip route del " + spoofed + "/32",
			setup: "iptables -t nat -A POSTROUTING -p udp --sport 51821 -j SNAT --to-source " + spoofed +
				":51821 && wg set wg0 listen-port 51821",
		},
		{
			// The same over IPv6: the home sends to the server's IPv6 address on the wan, from the spoofed one.
			xt: "ip6tables", rule: "-A FAMILY-HUB-TUN -d fc00::/7 -m mark --mark 0xfa000000 -j DROP", to: spoofed6,
			endpoint: "[" + spoofed6 + "]:51823", route: "ip -6 route replace " + spoofed6 + "/128 via " + home6[1],
			unroute: "ip -6 route del " + spoofed6 + "/128",
			setup: "ip6tables -t nat -A POSTROUTING -p udp --sport 51823 -j SNAT --to-source " + spoofed6 +
				" && wg set wg0 listen-port 51823 peer \"$(wg show wg0 peers)\" endpoint '[" + wanGW6 + "]:" + port + "'",
		},
	} {
		guard, err := hostTool(ctx, c.xt+" -t raw -S FAMILY-HUB-TUN; "+c.xt+" -t raw -S OUTPUT")
		require.NoError(t, err, guard)
		assert.Contains(t, guard, c.rule, c.xt)
		assert.Contains(t, guard, "-A OUTPUT -j FAMILY-HUB-TUN", c.xt)
		if o, err := hostTool(ctx, c.route); err != nil {
			t.Fatalf("route the spoofed address to the home: %v %s", err, o)
		}
		t.Cleanup(func() { _, _ = hostTool(context.Background(), c.unroute+" 2>/dev/null || true") })
		out, ok := f.exec(home, "sh", "-c", c.setup)
		require.True(t, ok, out)
		roamed := func() bool { return strings.Contains(wgShow("endpoints"), c.endpoint) }
		// One authenticated packet from the home: a ping into its tunnel. The server's mangle chain drops it inside,
		// after the device took its source for the peer's endpoint.
		roam := func() {
			require.Eventually(t, func() bool {
				_, _ = f.exec(home, "ping", "-c", "1", "-W", "1", "10.5.5.3")
				return roamed()
			}, 10*time.Second, 100*time.Millisecond, "the peer roams to %s", c.endpoint)
		}
		// sniff captures what leaves the VM for the spoofed address while the module sends through the tunnel.
		sniff := func() string {
			got := make(chan string, 1)
			go func() {
				o, _ := dockerCLI("run", "--rm", "--label", testLabel+"="+f.tag, "--network", "host", "--cap-add",
					"NET_RAW", "-v", probeBin+":/probe:ro", "--entrypoint", "/probe", toolImage, "sniff", c.to, "5s")
				got <- o
			}()
			time.Sleep(2 * time.Second) // the capture's container starts
			for range 3 {
				_, _ = f.exec(via, "/probe", "dial", farIP+":8080", "500ms")
			}
			return <-got
		}

		// The daemon repairs a roam: the endpoint goes back to the deployer's.
		roam()
		assert.Eventually(t, func() bool { return strings.Contains(wgShow("endpoints"), home2IP+":51820") },
			20*time.Second, 200*time.Millisecond, "%s: the daemon puts the endpoint back", c.xt)
		// Right after the repair the peer roams it again. The daemon is paused, so the device keeps the spoofed
		// address while the capture runs, as when the peer roams it again after every round's repair.
		f.cli("pause", daemon)
		roam()
		guarded := sniff()
		assert.True(t, roamed(), "the device still sends to %s", c.endpoint)
		assert.Contains(t, guarded, "listening")
		assert.Contains(t, guarded, "sent 0", "nothing leaves for %s: %s", c.to, guarded)

		// The positive control: without the jump to the guard (the daemon paused, so it cannot put it back
		// meanwhile), the same traffic leaves for the spoofed address.
		if o, err := hostTool(ctx, c.xt+" -t raw -D OUTPUT -j FAMILY-HUB-TUN"); err != nil {
			t.Fatalf("remove the %s guard's jump: %v %s", c.xt, err, o)
		}
		open := sniff()
		f.cli("unpause", daemon)
		assert.Contains(t, open, "to "+c.endpoint, "without the guard the device sends to %s: %s", c.to, open)
		assert.NotContains(t, open, "sent 0")
		t.Logf("%s: the capture of what leaves for %s, with the guard:\n%s\nwithout it:\n%s", c.xt, c.to, guarded,
			open)
		require.Eventually(t, func() bool {
			o, _ := hostTool(ctx, c.xt+" -t raw -S OUTPUT")
			return strings.Contains(o, "-A OUTPUT -j FAMILY-HUB-TUN")
		}, 20*time.Second, time.Second, "the daemon puts the %s guard's jump back", c.xt)
		assert.Eventually(t, func() bool { return strings.Contains(wgShow("endpoints"), home2IP+":51820") },
			20*time.Second, 200*time.Millisecond, "and the endpoint")
	}
}

// TestIntegrationTunnels drives the tunnels end to end: the target sees the home's address, the hub's and the
// deployer's own traffic never enters a tunnel, the kill switch on fails while the peer is away and the kill switch
// off goes direct and back, LAN is denied unless lan: true and then only through the tunnel, the MSS clamp saves a
// large download over a path MTU black hole, the endpoint is resolved again after the home's address changed, a
// restart restores everything (and a kill-switch module never starts without its rules), and removing the tunnels
// leaves no trace.
func TestIntegrationTunnels(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		t.Skip("five minutes of real tunnels, most of it waiting for WireGuard's timers: run it on a Mac or a Linux " +
			"box (docs/TESTING.md)")
	}
	// The daemon's kernel must have WireGuard: a link made in a namespace of a container's own says so, and the
	// host is left as it is.
	if out, err := dockerCLI("run", "--rm", "--label", testLabel+"=wg-check", "--cap-add", "NET_ADMIN", "--entrypoint",
		"ip", toolImage, "link", "add", "fht42wg", "type", "wireguard"); err != nil {
		t.Skipf("the Docker daemon's kernel has no WireGuard (%v: %s): the tunnels cannot be tested here", err,
			strings.TrimSpace(out))
	}
	e := newEnv(t)
	ctx := t.Context()
	tunImg, _ := tunnelImages(t)
	f := &tunnelFixture{env: e, dns: &resolver{hosts: map[string][]netip.Addr{}}, keys: t.TempDir(),
		hubKey: key(t), famKey: unclampedKey(t), home1Key: key(t), home2Key: key(t), wan: "fh-t42-wan-" + e.tag}
	psk, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	f.psk = psk
	f.dns.hosts["home1.t42.invalid"] = []netip.Addr{netip.MustParseAddr(home1IP)}
	f.dns.hosts["home2.t42.invalid"] = []netip.Addr{netip.MustParseAddr(home2IP)}
	wg := filepath.Join(t.TempDir(), "wireguard") // the Mac has no /sys: the VM's kernel has WireGuard built in
	require.NoError(t, os.Mkdir(wg, 0o700))
	f.opts = TunnelOptions{Image: tunImg, Every: 2 * time.Second, Grace: 10 * time.Second, GateTimeout: 20 * time.Second,
		CheckURL: "http://" + farIP + ":8080/cdn-cgi/trace", Resolve: f.dns.resolve, Module: wg}
	f.useTunnels(f.opts)
	t.Cleanup(func() {
		if out, err := hostTool(context.Background(), tunnelWipe); err != nil {
			t.Logf("wipe the tunnels: %v: %s", err, out)
		}
	})
	e.standIns()
	macPort := ""
	if desktop {
		macPort = macListener(t)
	}
	e.cli("network", "create", "--label", testLabel+"="+e.tag, "--subnet", wanNet, "--ipv6", "--subnet", wanNet6, f.wan)
	e.cli("run", "-d", "--name", "fh-t42-direct-"+e.tag, "--label", testLabel+"="+e.tag, "--network", "host",
		"--privileged", "-v", probeBin+":/probe:ro", "--entrypoint", "bash", toolImage, "-c", directScript)
	t.Cleanup(func() { _, _ = hostTool(context.Background(), "ip link del fht42d0 2>/dev/null || true") })
	home1 := f.home("home1", home1IP, f.home1Key, f.hubKey, "10.5.5.2", far1GW, &psk)

	a := e.probeSpec(moduleID("t42ta"), []string{"serve", ":8080", "--version", "a"}, nil)
	b := e.probeSpec(moduleID("t42tb"), []string{"serve", ":8080", "--version", "b"}, nil)
	ma, mb := MainName(a.ID), MainName(b.ID)
	routesHub := []tunnel.Route{
		{Source: tunnel.ModuleSource(a.ID), Tunnel: "hub", KillSwitch: true},
		{Source: tunnel.ModuleSource(b.ID), Tunnel: "hub", LAN: true},
	}

	// Before any tunnel: the baseline of the firewall with the modules' networks, and nothing of the tunnels on the
	// host.
	require.NoError(t, f.rt.Reconcile(ctx, nil))
	for _, s := range []jobs.Spec{a, b} {
		require.NoError(t, e.h.ensureNetwork(ctx, moduleNetworks(s.ID, false)[0]))
	}
	require.NoError(t, e.h.applyFirewall(ctx, false))
	baseline := e.show()
	empty := f.hostState()
	assert.NotContains(t, empty, "fhwg-")
	assert.NotContains(t, empty, "FAMILY-HUB-TUN")

	// The state comes first; the modules start through the gate, once their routes are pinned.
	f.put(f.state(1, home1IP+":51820", routesHub...))
	require.NoError(t, f.rt.Start(ctx, a))
	require.NoError(t, f.rt.Start(ctx, b))
	f.waitTunnel("hub", tunnel.StateUp, 60*time.Second)
	f.waitRoutes(30*time.Second, tunnel.RouteTunnel, tunnel.RouteTunnel)
	st := f.status()
	assert.False(t, st.Tunnels[0].LatestHandshake.IsZero())
	assert.Equal(t, "fhwg-1", st.Tunnels[0].Interface)
	// The applied generation follows at the deployer's next round that reads the daemon's status of it, which may be
	// just after the routes show up in their tunnel.
	assert.Eventually(t, func() bool {
		g := f.status().AppliedGeneration
		return g != nil && *g == 1
	}, 10*time.Second, 200*time.Millisecond, "the applied generation")
	assert.Contains(t, e.show(), "-A FAMILY-HUB -j FAMILY-HUB-TUN", "the firewall jumps to the tunnels' chain")

	// The target behind the home sees the home's address, for both modules; neither reaches what only the direct
	// way reaches, A because its kill switch pins it, B because its tunnel is up.
	assert.Equal(t, far1GW, f.sees(ma, farIP))
	assert.Equal(t, far1GW, f.sees(mb, farIP))
	assert.False(t, e.reach(ma, directIP+":8080"))
	assert.False(t, e.reach(mb, directIP+":8080"))
	assert.Greater(t, f.status().Tunnels[0].RxBytes, int64(0))

	// The hub's and the deployer's own traffic never enters a tunnel: they reach the direct target from the VM's
	// address and never the target behind the home; the hub still reaches the module on its network.
	got, ok := e.hubGet("http://" + directIP + ":8080/ip")
	assert.True(t, ok, got)
	assert.Equal(t, directGW, strings.TrimSpace(got), "the hub goes direct")
	assert.False(t, e.reach(e.hub, farIP+":8080"), "the hub never enters a tunnel")
	assert.True(t, e.reach(e.dep, directIP+":8080"), "the deployer goes direct")
	assert.False(t, e.reach(e.dep, farIP+":8080"), "the deployer never enters a tunnel")
	got, ok = e.hubGet("http://" + ma + ":8080/")
	assert.True(t, ok, got)
	assert.Equal(t, "version a", got, "module and hub on the module's bridge are untouched")

	// LAN: denied by default; with lan: true only through the tunnel, never to the server's own private networks.
	assert.False(t, e.reach(ma, lanIP+":8080"), "A has LAN off")
	assert.True(t, e.reach(mb, lanIP+":8080"), "B has LAN on: the home LAN through its tunnel")
	gw := e.gateway(NetworkName(b.ID))
	privates := map[string]string{ // reached without the firewall (below)
		"the host":              gw + ":" + hostPort,
		"the metadata endpoint": metaIP + ":80",
	}
	if desktop {
		privates["the Mac"] = "host.docker.internal:" + macPort
	}
	isolated := map[string]string{ // Docker keeps them apart anyway
		"the hub's Mongo": e.ipOn(e.mongo, e.core) + ":27017",
		"another module":  e.ipOn(ma, NetworkName(a.ID)) + ":8080",
	}
	for _, m := range []map[string]string{privates, isolated} {
		for what, target := range m {
			assert.False(t, e.reach(mb, target), "LAN on still blocks %s (%s)", what, target)
		}
	}
	e.removeFirewall()
	for what, target := range privates {
		assert.True(t, e.reach(mb, target), "without the firewall %s (%s) is reached: the target is real", what, target)
	}
	require.NoError(t, e.h.applyFirewall(ctx, false))
	assert.False(t, e.reach(mb, gw+":"+hostPort))
	require.Eventually(t, func() bool {
		o, _ := hostTool(ctx, "iptables -S FAMILY-HUB-TUN")
		return strings.Contains(o, "TCPMSS")
	}, 20*time.Second, time.Second, "the daemon fills the chain the firewall made again")

	// MSS: a large download over the black hole works with the clamp, and stalls without it (the daemon paused,
	// so it cannot put the rule back meanwhile).
	big := "http://" + farIP + ":8080/big?n=4000000"
	out, ok := e.exec(mb, "/probe", "size", big, "20s")
	assert.True(t, ok, "a large download through the tunnel: %s", out)
	daemon := "fh-tunnel-" + e.h.stackID()
	e.cli("pause", daemon)
	clamp := "iptables -D FAMILY-HUB-TUN -o fhwg-+ -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu"
	if o, err := hostTool(ctx, clamp); err != nil {
		t.Fatalf("remove the clamp: %v %s", err, o)
	}
	out, ok = e.exec(mb, "/probe", "size", big, "8s")
	assert.False(t, ok, "without the clamp the download stalls: %s", out)
	e.cli("unpause", daemon)
	require.Eventually(t, func() bool {
		o, _ := hostTool(ctx, "iptables -S FAMILY-HUB-TUN")
		return strings.Contains(o, "TCPMSS")
	}, 20*time.Second, time.Second, "the daemon puts the clamp back")
	out, ok = e.exec(mb, "/probe", "size", big, "20s")
	assert.True(t, ok, "with it back the download works again: %s", out)
	logs := e.cli("logs", daemon)
	assert.Contains(t, logs, "put back what was removed or changed on the host")
	assert.NotContains(t, logs, f.hubKey.String(), "the daemon never logs a key")
	assert.NotContains(t, logs, psk.String())

	// The exit check: one request through the tunnel's interface.
	c, err := f.rt.CheckTunnel(ctx, "hub")
	require.NoError(t, err)
	assert.Equal(t, tunnel.Check{OK: true, ExitIP: far1GW, Country: "PL", Colo: "WAW"}, c)

	// The kill switch with the peer away: a family tunnel whose home is not there yet. Next to it, tunnels this host
	// may not take, each in error alone: an address in a network of the host's (a dummy link of the VM's), the family
	// tunnel's address again, a family's peer whose name gives a private address, and an address that is not private.
	if o, err := hostTool(ctx, "ip link add fht42dum type dummy && ip addr add 10.99.77.1/24 dev fht42dum && "+
		"ip link set fht42dum up"); err != nil {
		t.Fatalf("add the dummy link: %v %s", err, o)
	}
	t.Cleanup(func() { _, _ = hostTool(context.Background(), "ip link del fht42dum 2>/dev/null || true") })
	f.dns.mu.Lock()
	f.dns.hosts["lan.t42.invalid"] = []netip.Addr{netip.MustParseAddr(lanIP)}
	f.dns.mu.Unlock()
	refused := map[string]string{
		"f-1111111111111111": "its address 10.99.77.5 is taken on the host",
		"f-2222222222222222": "its address 10.5.5.3 is another tunnel's already",
		"f-3333333333333333": "the peer's address " + lanIP + " is not public",
		"f-4444444444444444": "the address 203.0.113.99 is not a private one",
	}
	extra := func(id, addr, endpoint string) tunnel.Tunnel {
		return tunnel.Tunnel{ID: id, Type: "wireguard", WireGuard: &tunnel.WireGuard{PrivateKey: key(t).String(),
			Address: addr, Peer: tunnel.Peer{PublicKey: key(t).PublicKey().String(), Endpoint: endpoint}}}
	}
	routesFam := []tunnel.Route{
		{Source: tunnel.ModuleSource(a.ID), Tunnel: familyID, KillSwitch: true},
		{Source: tunnel.ModuleSource(b.ID), Tunnel: familyID, LAN: true},
	}
	s2 := f.state(2, home1IP+":51820", routesFam...)
	s2.Tunnels = append(s2.Tunnels, f.family(),
		extra("f-1111111111111111", "10.99.77.5/32", "198.51.100.9:51820"),
		extra("f-2222222222222222", "10.5.5.3/32", "198.51.100.9:51820"),
		extra("f-3333333333333333", "10.6.6.3/32", "lan.t42.invalid:51820"),
		extra("f-4444444444444444", "203.0.113.99/32", "198.51.100.9:51820"))
	f.put(s2)
	f.waitTunnel(familyID, tunnel.StateDown, 40*time.Second)
	f.waitRoutes(20*time.Second, tunnel.RouteBlocked, tunnel.RouteDirect)
	assert.Equal(t, "", f.sees(ma, farIP), "the kill switch on: blocked")
	assert.False(t, e.reach(ma, directIP+":8080"), "and never direct")
	assert.Equal(t, directGW, f.sees(mb, directIP), "the kill switch off: direct while the tunnel is down")
	st = f.status()
	assert.False(t, st.Tunnels[1].DownSince.IsZero())
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State, "the hub's tunnel goes on")
	for _, ts := range st.Tunnels[2:] {
		assert.Equal(t, tunnel.StateError, ts.State, ts.ID)
		assert.Contains(t, ts.Error, refused[ts.ID], ts.ID)
	}
	addrs, err := hostTool(ctx, "ip -o -4 addr show")
	require.NoError(t, err, addrs)
	assert.Contains(t, addrs, "10.99.77.1/24")
	assert.NotContains(t, addrs, "10.99.77.5", "a network of the host's never gets a tunnel's address")
	host := f.hostState()
	for _, n := range []string{"fhwg-3", "fhwg-4", "fhwg-5", "fhwg-6"} {
		assert.NotContains(t, host, "\n"+n+"\n", "no interface for a refused tunnel")
	}
	famApplied := f.appliedAt(familyID)
	home2 := f.home("home2", home2IP, f.home2Key, f.famKey, "10.5.5.3", far2GW, nil)
	f.waitTunnel(familyID, tunnel.StateUp, 60*time.Second)
	f.waitRoutes(20*time.Second, tunnel.RouteTunnel, tunnel.RouteTunnel)
	// The family's key is not clamped, as the stack's profile's: the kernel's clamped copy is the same key, so the
	// device was built once and is left alone round after round, its applied_at where it was while the home was away.
	time.Sleep(3 * f.opts.Every)
	assert.Equal(t, famApplied, f.appliedAt(familyID), "no new build while nothing changed")
	assert.NotRegexp(t, `put back what was removed or changed on the host.*the WireGuard device fhwg-2`,
		e.cli("logs", daemon), "the family's device is never configured again")
	assert.Equal(t, far2GW, f.sees(mb, farIP), "back in the tunnel after a fresh handshake: the second home's exit")
	assert.False(t, e.reach(mb, directIP+":8080"))
	assert.Equal(t, far2GW, f.sees(ma, farIP))

	// Each interface takes in replies to its own address only: the hub tunnel's home cannot reach into the
	// connections of the family tunnel's, though conntrack matches a reply whatever interface it comes in by. B opens
	// a UDP "connection" through the family tunnel (masqueraded to 10.5.5.3:40000), and the first home sends a reply
	// to it, from the far end's address and port, into the hub's tunnel. The reverse path filter is loose on fhwg-1,
	// as systemd sets it on most hosts, so only the chain stands in the way.
	mangle, _ := hostTool(ctx, "iptables -t mangle -S FAMILY-HUB-TUN")
	for iface, addr := range map[string]string{"fhwg-1": "10.5.5.2", "fhwg-2": "10.5.5.3"} {
		assert.True(t, slices.ContainsFunc(strings.Split(mangle, "\n"), func(l string) bool {
			return strings.Contains(l, "-i "+iface+" ") && strings.Contains(l, "-d "+addr+"/32") && strings.HasSuffix(l, "-j RETURN")
		}), "%s takes replies to %s only: %s", iface, addr, mangle)
	}
	assert.Contains(t, mangle, "-A FAMILY-HUB-TUN -i fhwg-+ -j DROP")
	assert.NotContains(t, mangle, "10.99.77.5")
	assert.NotContains(t, mangle, "10.6.6.3")
	out, ok = e.exec(home1, "sh", "-c", `wg set wg0 peer "$(cat /keys/peer.pub)" allowed-ips 10.5.5.2/32,10.5.5.3/32`)
	require.True(t, ok, out)
	if o, err := hostTool(ctx, "sysctl -qw net.ipv4.conf.fhwg-1.rp_filter=2"); err != nil {
		t.Fatalf("loose reverse path on fhwg-1: %v %s", err, o)
	}
	inject := func() string {
		got := make(chan string, 1)
		go func() {
			o, _ := dockerCLI("exec", mb, "/probe", "udp", ":40000", farIP+":40000", "5s")
			got <- o
		}()
		time.Sleep(2 * time.Second)
		for range 3 {
			_, _ = e.exec(home1, "ip", "netns", "exec", "far", "/probe", "spoof", farIP, "10.5.5.3:40000", "injected")
			time.Sleep(200 * time.Millisecond)
		}
		return <-got
	}
	seen := inject()
	assert.Contains(t, seen, "sent", "B's datagram left: %s", seen)
	assert.NotContains(t, seen, "injected", "a reply into another tunnel's connection is dropped")
	// Without the chain's last rule (the daemon paused, so it cannot put it back meanwhile) it gets through: the test
	// sees what it says it sees.
	e.cli("pause", daemon)
	if o, err := hostTool(ctx, "iptables -t mangle -D FAMILY-HUB-TUN -i fhwg-+ -j DROP"); err != nil {
		t.Fatalf("remove the drop: %v %s", err, o)
	}
	seen = inject()
	e.cli("unpause", daemon)
	assert.Contains(t, seen, `got "injected" from `+farIP+":40000", "without the binding the reply gets in")
	require.Eventually(t, func() bool {
		o, _ := hostTool(ctx, "iptables -t mangle -S FAMILY-HUB-TUN")
		return strings.Contains(o, "-A FAMILY-HUB-TUN -i fhwg-+ -j DROP")
	}, 20*time.Second, time.Second, "the daemon puts the drop back")
	f.egressGuard(home2, mb, daemon)
	e.cli("rm", "-f", home2)

	// The endpoint again after the home's address changed: the hub tunnel by a hostname; the home moves, the tunnel
	// goes down (180 s after its last handshake), the kill switch holds, and once the name gives the new address the
	// tunnel comes back.
	f.put(f.state(3, "home1.t42.invalid:51820", routesHub...))
	f.waitRoutes(30*time.Second, tunnel.RouteTunnel, tunnel.RouteTunnel)
	require.Eventually(t, func() bool { return f.sees(mb, farIP) == far1GW }, 30*time.Second, time.Second)
	assert.Eventually(t, func() bool { return !strings.Contains(f.hostState(), "fhwg-2") }, 20*time.Second, time.Second,
		"the family tunnel's interface is gone with it")
	e.cli("network", "disconnect", f.wan, home1)
	e.cli("network", "connect", "--ip", home1Moved, f.wan, home1)
	_, _ = e.exec(home1, "ip", "route", "del", "default")
	// The router came back with a new address and forgot its session, as a home router does after a reconnect: it
	// cannot roam to us by itself, so only our side finding its new address brings the tunnel back.
	out, ok = e.exec(home1, "sh", "-c", `p=$(cat /keys/peer.pub) && wg set wg0 peer "$p" remove && `+
		`wg set wg0 peer "$p" allowed-ips 10.5.5.2/32 preshared-key /keys/psk`)
	require.True(t, ok, out)
	f.waitTunnel("hub", tunnel.StateDown, 5*time.Minute)
	f.waitRoutes(20*time.Second, tunnel.RouteBlocked, tunnel.RouteDirect)
	assert.Equal(t, "", f.sees(ma, farIP))
	assert.False(t, e.reach(ma, directIP+":8080"), "the kill switch on: never direct")
	assert.Equal(t, directGW, f.sees(mb, directIP))
	f.dns.mu.Lock()
	f.dns.hosts["home1.t42.invalid"] = []netip.Addr{netip.MustParseAddr(home1Moved)}
	f.dns.mu.Unlock()
	f.waitTunnel("hub", tunnel.StateUp, 90*time.Second)
	f.waitRoutes(20*time.Second, tunnel.RouteTunnel, tunnel.RouteTunnel)
	assert.Equal(t, far1GW, f.sees(mb, farIP))
	assert.Equal(t, far1GW, f.sees(ma, farIP))
	changed := f.logs.FilterMessage("a peer's address changed").All()
	require.NotEmpty(t, changed)
	assert.Equal(t, home1Moved, changed[0].ContextMap()["to"])

	// A host restart: the modules and the daemon are gone, and so is everything in the kernel. A deployer that cannot
	// run the daemon starts the kill-switch module not at all, and the other one direct.
	require.NoError(t, f.rt.Stop(ctx, a))
	require.NoError(t, f.rt.Stop(ctx, b))
	f.rt.Close()
	out, err = hostTool(ctx, tunnelWipe)
	require.NoError(t, err, out)
	broken := f.opts
	broken.Image = "fh-t42-missing:" + e.tag
	f.rt = nil
	f.useTunnels(broken)
	require.NoError(t, f.rt.Reconcile(ctx, []jobs.Spec{a, b}))
	err = f.rt.Start(ctx, a)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kill switch is on")
	res, err := dockerAPI.ContainerInspect(ctx, ma, client.ContainerInspectOptions{})
	assert.True(t, err != nil || !res.Container.State.Running, "A never runs without its rules")
	require.NoError(t, f.rt.Start(ctx, b))
	assert.Equal(t, directGW, f.sees(mb, directIP), "the kill switch off starts direct")
	require.NoError(t, f.rt.Stop(ctx, b))

	// The deployer that can: everything comes back.
	f.useTunnels(f.opts)
	require.NoError(t, f.rt.Reconcile(ctx, []jobs.Spec{a, b}))
	require.NoError(t, f.rt.Start(ctx, a))
	require.NoError(t, f.rt.Start(ctx, b))
	f.waitTunnel("hub", tunnel.StateUp, 90*time.Second)
	f.waitRoutes(30*time.Second, tunnel.RouteTunnel, tunnel.RouteTunnel)
	assert.Equal(t, far1GW, f.sees(ma, farIP))
	assert.Equal(t, far1GW, f.sees(mb, farIP))
	assert.True(t, e.reach(mb, lanIP+":8080"))

	// No tunnels: no trace. The firewall is the baseline again, and nothing of the tunnels is on the host.
	f.put(tunnel.State{Generation: 4})
	require.Eventually(t, func() bool {
		_, err := dockerAPI.ContainerInspect(ctx, daemon, client.ContainerInspectOptions{})
		return err != nil
	}, 60*time.Second, time.Second, "the daemon goes once it reported the host clean")
	assert.Equal(t, empty, f.hostState(), "no links, rules, routes or chains are left")
	assert.Equal(t, baseline, e.show(), "the firewall is what it was before the tunnels")
	assert.NoDirExists(t, filepath.Join(e.stack, dirTunnel))
	raw, err := os.ReadFile(filepath.Join(e.stack, "data", "deployer", StoreFile))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "tunnels", "runtime.json never holds the tunnels")
	raw, err = os.ReadFile(filepath.Join(e.stack, "data", "deployer", TunnelsFile))
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"generation": 4`, "tunnels.json keeps the generation")
	assert.NotContains(t, string(raw), f.hubKey.String())
	assert.Equal(t, directGW, f.sees(mb, directIP), "the modules go direct again")
	assert.Equal(t, directGW, f.sees(ma, directIP))
}
