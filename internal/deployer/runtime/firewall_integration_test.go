//go:build integration

package runtime

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

const (
	// metaIP stands in for a cloud's metadata endpoint. It is a link-local address like 169.254.169.254, so the
	// firewall's 169.254.0.0/16 rule covers it the same way, but not that address itself: on cloud CI runners
	// (Azure) the host already routes 169.254.169.254 to the real metadata service, which would beat the stand-in.
	metaIP     = "169.254.123.254"
	metaUDP    = "9999"  // the metadata stand-in's UDP listener
	hostPort   = "18080" // the host's own TCP listener
	hostUDP    = "18081" // the host's own UDP listener (spoofTargets)
	metaScript = `set -e
ip netns add fht42meta
ip link add fht42m0 type veth peer name fht42m1
ip link set fht42m1 netns fht42meta
ip addr add 169.254.123.1/24 dev fht42m0
ip link set fht42m0 up
ip netns exec fht42meta ip addr add ` + metaIP + `/24 dev fht42m1
ip netns exec fht42meta ip link set fht42m1 up
ip netns exec fht42meta ip link set lo up
ip netns exec fht42meta ip route add default via 169.254.123.1
ip netns exec fht42meta /probe udp ` + metaIP + `:` + metaUDP + ` &
exec ip netns exec fht42meta /probe serve ` + metaIP + `:80`
	// dockerJumpBack puts Docker's own jump from FORWARD to DOCKER-USER back, should a test have left it out.
	dockerJumpBack = "iptables -C FORWARD -j DOCKER-USER 2>/dev/null || iptables -I FORWARD 1 -j DOCKER-USER"
)

// standIns starts what the firewall must keep modules and build steps from: a listener in the host's (the VM's)
// own network namespace, and a link-local metadata stand-in (metaIP) behind a veth in a namespace of its own, which
// the host reaches by routing, as a cloud's metadata endpoint. Removing their containers removes the namespace and
// the veth.
func (e *env) standIns() {
	e.t.Helper()
	label := testLabel + "=" + e.tag
	e.cli("run", "-d", "--name", "fh-t42-listen-"+e.tag, "--label", label, "--network", "host",
		"-v", probeBin+":/probe:ro", alpine, "/probe", "serve", ":"+hostPort)
	e.cli("run", "-d", "--name", e.metaName(), "--label", label, "--network", "host", "--privileged",
		"-v", probeBin+":/probe:ro", "--entrypoint", "bash", toolImage, "-c", metaScript)
	e.t.Cleanup(func() {
		// The veth goes with the namespace, but say so explicitly in case the namespace outlives its container.
		_, _ = hostTool(context.Background(), "ip link del fht42m0 2>/dev/null || true")
	})
	require.Eventually(e.t, func() bool {
		_, ok := e.exec("fh-t42-listen-"+e.tag, "/probe", "dial", "127.0.0.1:"+hostPort)
		return ok
	}, 20*time.Second, 200*time.Millisecond)
}

func (e *env) metaName() string { return "fh-t42-meta-" + e.tag }

func (e *env) removeFirewall() {
	e.t.Helper()
	out, err := hostTool(e.t.Context(), "fh-firewall remove")
	require.NoError(e.t, err, out)
}

// show prints the firewall as the host has it, IPv4 and then IPv6.
func (e *env) show() string {
	e.t.Helper()
	out, err := hostTool(e.t.Context(), "fh-firewall show")
	require.NoError(e.t, err, out)
	return out
}

// reach tells whether container opens a TCP connection to target.
func (e *env) reach(container, target string) bool {
	e.t.Helper()
	_, ok := e.exec(container, "/probe", "dial", target, "3s")
	return ok
}

func (e *env) ipOn(container, network string) string {
	e.t.Helper()
	ep := e.inspect(container).Container.NetworkSettings.Networks[network]
	require.NotNil(e.t, ep, "%s is on %s", container, network)
	return ep.IPAddress.String()
}

func (e *env) gateway(network string) string {
	e.t.Helper()
	return e.gatewayOf(network, false)
}

// gatewayOf returns a network's IPv4 or IPv6 gateway; "" when it has none.
func (e *env) gatewayOf(network string, v6 bool) string {
	e.t.Helper()
	res, err := dockerAPI.NetworkInspect(e.t.Context(), network, client.NetworkInspectOptions{})
	require.NoError(e.t, err)
	for _, c := range res.Network.IPAM.Config {
		if c.Gateway.IsValid() && c.Gateway.Is6() == v6 {
			return c.Gateway.String()
		}
	}
	return ""
}

// subnetOf returns a network's IPv4 or IPv6 subnet; "" when it has none.
func (e *env) subnetOf(network string, v6 bool) string {
	e.t.Helper()
	res, err := dockerAPI.NetworkInspect(e.t.Context(), network, client.NetworkInspectOptions{})
	require.NoError(e.t, err)
	for _, c := range res.Network.IPAM.Config {
		if c.Subnet.IsValid() && c.Subnet.Addr().Is6() == v6 {
			return c.Subnet.Masked().String()
		}
	}
	return ""
}

// onDefaultBridge starts a container on Docker's default bridge with Docker's default capabilities, NET_RAW among
// them: what a build step of Docker's own builder is.
func (e *env) onDefaultBridge(name string, args ...string) string {
	e.t.Helper()
	full := "fh-t42-" + name + "-" + e.tag
	e.cli(append([]string{"run", "-d", "--name", full, "--label", testLabel + "=" + e.tag, "--network", "bridge",
		"-v", probeBin + ":/probe:ro", alpine, "/probe"}, args...)...)
	return full
}

// macListener listens on the Mac's loopback, which Docker Desktop's host.docker.internal leads to.
func macListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// Isolation (§5.8): a module reaches the public internet, the hub and its own network, and nothing else: not
// another module, the hub's Mongo, the host, a cloud metadata endpoint or the LAN. Every blocked target is first
// shown reachable without the firewall, so the test proves the rules and not an empty target.
func TestIntegrationIsolation(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	macPort := ""
	if desktop {
		macPort = macListener(t)
	}
	a := e.probeSpec(moduleID("t42a"), []string{"serve", ":8080", "--version", "a"}, nil)
	b := e.probeSpec(moduleID("t42b"), []string{"serve", ":8080", "--version", "b"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, a))
	require.NoError(t, e.rt.Start(ctx, b))
	ma, mb := MainName(a.ID), MainName(b.ID)
	gw := e.gateway(NetworkName(a.ID))
	bridgeGW := e.gateway("bridge")
	hubOnA := e.ipOn(e.hub, NetworkName(a.ID))
	mongo := e.ipOn(e.mongo, e.core)
	other := e.ipOn(mb, NetworkName(b.ID))

	e.removeFirewall()
	for _, target := range []string{gw + ":" + hostPort, bridgeGW + ":" + hostPort, metaIP + ":80"} {
		assert.True(t, e.reach(ma, target), "without the firewall %s is reachable: the target is real", target)
	}
	if desktop {
		assert.True(t, e.reach(ma, "host.docker.internal:"+macPort), "without the firewall the Mac is reachable")
	}

	require.NoError(t, e.rt.Reconcile(ctx, []jobs.Spec{a, b}))
	blocked := map[string]string{
		"another module":        other + ":8080",
		"the hub's Mongo":       mongo + ":27017",
		"the host (gateway)":    gw + ":" + hostPort,
		"the host (docker0)":    bridgeGW + ":" + hostPort,
		"the metadata endpoint": metaIP + ":80",
	}
	if desktop {
		blocked["the LAN (the Mac)"] = "host.docker.internal:" + macPort
	}
	for what, target := range blocked {
		assert.False(t, e.reach(ma, target), "%s (%s) is blocked", what, target)
	}
	assert.True(t, e.reach(ma, hubOnA+":8080"), "the hub on the module's own /24 stays reachable")
	assert.True(t, e.reach(ma, "1.1.1.1:443"), "the public internet stays reachable")
	out, ok := e.exec(ma, "/probe", "resolve", "example.com")
	assert.True(t, ok, "DNS works: %s", out)
	got, ok := e.hubGet("http://" + mb + ":8080/")
	assert.True(t, ok, got)
	assert.Equal(t, "version b", got, "the hub reaches every module")
}

// A build step of Docker's own builder runs on Docker's default bridge, outside the module pool: module builds have
// left it for the module builder, but `docker compose build` of the stack runs there, and the firewall
// covers it, over IPv6 as well where the bridge has it (a step could reach the host at the bridge's IPv6
// gateway while IPv4 was blocked).
func TestIntegrationBuildStepIsBlocked(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	bridgeGW := e.gateway("bridge")
	// Azure's host agent endpoint: its WireServer port, and its DNS, which is an Azure VM's resolver. Both
	// answer only on an Azure VM, as CI's runners are.
	azureWire, azureDNS := "168.63.129.16:80", "168.63.129.16:53"
	targets := []string{metaIP + ":80", bridgeGW + ":" + hostPort, "1.1.1.1:443", azureWire, azureDNS}
	host6 := ""
	if gw6 := e.gatewayOf("bridge", true); gw6 != "" {
		host6 = gw6 + ":" + hostPort
		targets = append(targets, host6)
	}

	buildLog := func() string {
		dir := t.TempDir()
		var run strings.Builder
		run.WriteString("RUN echo nonce-" + randHex(8))
		for _, target := range targets {
			i := strings.LastIndex(target, ":")
			host, port := target[:i], target[i+1:]
			run.WriteString(" && (nc -z -w 3 " + host + " " + port + " && echo REACH-OPEN " + target + " || echo REACH-BLOCKED " + target + ")")
		}
		run.WriteString(" && (nslookup example.com >/dev/null 2>&1 && echo DNS-OK || echo DNS-FAILED)")
		df := "FROM " + alpine + "\n" + run.String() + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o600))
		// Docker's own builder, as `docker compose build` uses it; the result stays in its cache only.
		log, err := dockerCLI("build", "--progress=plain", "--output", "type=cacheonly", dir)
		require.NoError(t, err, log)
		return log
	}
	// Only the step's output counts, "#7 3.080 REACH-…", never the echo of the RUN line itself.
	output := func(log, what string) []string {
		return regexp.MustCompile(`(?m)^#\d+ \d+\.\d+ (` + what + `)\s*$`).FindStringSubmatch(log)
	}
	state := func(log, target string) string {
		m := output(log, `REACH-(?:OPEN|BLOCKED) `+regexp.QuoteMeta(target))
		require.NotNil(t, m, "no result for %s in\n%s", target, log)
		return strings.Fields(strings.TrimPrefix(m[1], "REACH-"))[0]
	}

	log := buildLog()
	assert.Equal(t, "BLOCKED", state(log, metaIP+":80"), "a build step cannot reach the link-local metadata stand-in")
	assert.Equal(t, "BLOCKED", state(log, bridgeGW+":"+hostPort), "nor the host")
	if host6 != "" {
		assert.Equal(t, "BLOCKED", state(log, host6), "nor the host over IPv6")
	}
	assert.Equal(t, "OPEN", state(log, "1.1.1.1:443"), "but the internet")
	assert.NotNil(t, output(log, "DNS-OK"), "and DNS:\n%s", log)
	walled := log

	e.removeFirewall()
	log = buildLog()
	assert.Equal(t, "OPEN", state(log, metaIP+":80"), "without the firewall the build step reaches the stand-in")
	assert.Equal(t, "OPEN", state(log, bridgeGW+":"+hostPort))
	if host6 != "" {
		assert.Equal(t, "OPEN", state(log, host6), "and the host over IPv6")
	} else {
		t.Log("the default bridge has no IPv6 here: the IPv6 part is not run")
	}
	if state(log, azureWire) == "OPEN" && state(log, azureDNS) == "OPEN" {
		assert.Equal(t, "BLOCKED", state(walled, azureWire), "with the firewall a build step cannot reach the WireServer")
		assert.Equal(t, "OPEN", state(walled, azureDNS), "but Azure's DNS, the VM's resolver")
	} else {
		t.Log("no Azure host agent endpoint answers here: the Azure part is not run")
	}
}

// The firewall is idempotent: applying it again writes nothing, its jumps stay the first rules, exactly once, even
// after something was put in front of them, and remove leaves nothing behind.
func TestIntegrationFirewallIsIdempotent(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	first := e.show()
	out, err := e.h.runFirewall(ctx, e.h.fwArgs)
	require.NoError(t, err, out)
	assert.Contains(t, out, "fh-firewall: in place (", "a second apply writes nothing")
	assert.NotContains(t, out, "missing:")
	assert.NotContains(t, out, "changed:")
	assert.Equal(t, first, e.show(), "and changes nothing")

	assert.Contains(t, first, "-A DOCKER-USER -j FAMILY-HUB\n")
	assert.Contains(t, first, "-A INPUT -j FAMILY-HUB-INPUT\n")
	assert.NotContains(t, first, "-A FORWARD -j FAMILY-HUB\n", "FORWARD reaches it through Docker's DOCKER-USER")
	pool := DefaultSubnetPool.String()
	bridgeNet := e.subnetOf("bridge", false)
	for _, rule := range []string{
		"-A FAMILY-HUB -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN",
		"-A FAMILY-HUB-INPUT -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN",
		"-A FAMILY-HUB -s " + pool + " -m physdev --physdev-is-bridged -j RETURN",
		"-A FAMILY-HUB -s " + pool + " -d 10.0.0.0/8 -j DROP",
		"-A FAMILY-HUB -s " + pool + " -d 172.16.0.0/12 -j DROP",
		"-A FAMILY-HUB -s " + pool + " -d 192.168.0.0/16 -j DROP",
		"-A FAMILY-HUB -s " + pool + " -d 169.254.0.0/16 -j DROP",
		"-A FAMILY-HUB -s " + pool + " -d 168.63.129.16/32 -j DROP", // Azure's WireServer: a public address
		// DNS to it passes: it is also an Azure VM's resolver.
		"-A FAMILY-HUB -s " + pool + " -d 168.63.129.16/32 -p udp -m udp --dport 53 -j RETURN",
		"-A FAMILY-HUB -s " + pool + " -d 168.63.129.16/32 -p tcp -m tcp --dport 53 -j RETURN",
		"-A FAMILY-HUB -s " + pool + " -d 100.64.0.0/10 -j DROP",
		"-A FAMILY-HUB-INPUT -s " + pool + " -j DROP",
		"-A FAMILY-HUB ! -s " + bridgeNet + " -i docker0 -j DROP",
		"-A FAMILY-HUB-INPUT -i docker0 -j DROP",
	} {
		assert.Contains(t, first, rule+"\n")
	}
	build, err := dockerAPI.NetworkInspect(ctx, e.h.cfg.BuildNetwork, client.NetworkInspectOptions{})
	require.NoError(t, err)
	buildIf := "br-" + build.Network.ID[:12]
	assert.Contains(t, first, "-A FAMILY-HUB ! -s "+build.Network.IPAM.Config[0].Subnet.String()+" -i "+buildIf+" -j DROP\n",
		"the build network's bridge: a forged source is dropped")
	assert.Contains(t, first, "-A FAMILY-HUB-INPUT -i "+buildIf+" -j DROP\n")
	assert.Contains(t, first, "-A FAMILY-HUB -s "+bridgeNet+" -d 169.254.0.0/16 -j DROP\n", "build steps too")
	azureDNS := strings.Index(first, "-A FAMILY-HUB -s "+bridgeNet+" -d 168.63.129.16/32 -p udp -m udp --dport 53 -j RETURN\n")
	azureDrop := strings.Index(first, "-A FAMILY-HUB -s "+bridgeNet+" -d 168.63.129.16/32 -j DROP\n")
	assert.True(t, azureDNS >= 0 && azureDrop > azureDNS,
		"a build step's DNS to Azure's resolver passes before the rest of that address is dropped")
	for _, d := range e.h.selfInfo().DNS {
		assert.Contains(t, first, "-A FAMILY-HUB -s "+pool+" -d "+d.String()+"/32 -p udp -m udp --dport 53 -j RETURN\n")
	}
	// The resolvers the default bridge's containers ask that the deployer does not (systemd-resolved's upstream
	// servers): DNS to them passes from the default bridge only.
	e.h.fwMu.Lock()
	own := e.h.bridgeDNS(ctx, e.h.selfInfo().DNS) // what the apply above read
	e.h.fwMu.Unlock()
	for _, f := range own {
		d := f.resolver.String()
		assert.Equal(t, bridgeNet, f.source.String())
		assert.Contains(t, first, "-A FAMILY-HUB -s "+bridgeNet+" -d "+d+"/32 -p udp -m udp --dport 53 -j RETURN\n")
		if d != "168.63.129.16" { // open to every source anyway
			assert.NotContains(t, first, "-A FAMILY-HUB -s "+pool+" -d "+d+"/32 -p udp -m udp --dport 53 -j RETURN\n")
		}
	}
	if e.gatewayOf("bridge", true) != "" {
		assert.Contains(t, first, "# ip6tables-", "the default bridge has IPv6: so has the firewall")
		assert.Contains(t, first, "-A FAMILY-HUB-INPUT -p ipv6-icmp -m icmp6 --icmpv6-type 135 -j RETURN\n")
	}

	// Something put in front of the jump: the next apply moves the jump back to the top, keeps the other rule and
	// leaves one jump.
	out, err = hostTool(ctx, "iptables -I DOCKER-USER 1 -s 192.0.2.1/32 -j RETURN")
	require.NoError(t, err, out)
	out, err = e.h.runFirewall(ctx, e.h.fwArgs)
	require.NoError(t, err, out)
	assert.Contains(t, out, "fh-firewall: changed: the IPv4 jump from DOCKER-USER to FAMILY-HUB was not its first rule\n")
	out, err = hostTool(ctx, "iptables -S DOCKER-USER && iptables -D DOCKER-USER -s 192.0.2.1/32 -j RETURN")
	require.NoError(t, err, out)
	rules := regexp.MustCompile(`(?m)^-A DOCKER-USER .*$`).FindAllString(out, -1)
	require.NotEmpty(t, rules, out)
	assert.Equal(t, "-A DOCKER-USER -j FAMILY-HUB", rules[0], out)
	assert.Equal(t, 1, strings.Count(out, "-A DOCKER-USER -j FAMILY-HUB\n"), out)
	assert.Contains(t, out, "-A DOCKER-USER -s 192.0.2.1/32 -j RETURN")

	e.removeFirewall()
	out, err = hostTool(ctx, "iptables -S; iptables -S INPUT; ip6tables -S 2>/dev/null; true")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "FAMILY-HUB", "remove leaves nothing behind")
}

// The firewall stays applied: what a flush or a reload of the host's firewall removes, the supervisor's
// next recheck puts back, with a warning. When FORWARD has lost Docker's own jump to DOCKER-USER (iptables -F
// takes it too), the firewall hooks into FORWARD itself until the jump is back.
func TestIntegrationFirewallStaysApplied(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	m := e.probeSpec(moduleID("t42r"), []string{"serve", ":8080"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, m))
	t.Cleanup(func() { _, _ = hostTool(context.Background(), dockerJumpBack) })
	main, meta := MainName(m.ID), metaIP+":80"
	require.False(t, e.reach(main, meta))

	// A connection a module opened while the firewall was gone ends as soon as it is applied again: it is checked
	// packet by packet, only replies to what others opened pass at once.
	e.removeFirewall()
	gw := e.gateway(NetworkName(m.ID))
	holds := []string{"http://" + gw + ":" + hostPort + "/", "http://" + metaIP + "/"}
	held := func(i int) string {
		out, _ := e.exec(main, "cat", "/tmp/hold"+strconv.Itoa(i))
		return out
	}
	for i, url := range holds {
		out, err := dockerCLI("exec", "-d", main, "sh", "-c", "/probe hold "+url+" 60s >/tmp/hold"+strconv.Itoa(i)+" 2>&1")
		require.NoError(t, err, out)
		require.Eventually(t, func() bool { return strings.Contains(held(i), "ok\n") }, 10*time.Second, 200*time.Millisecond,
			"%s is open", url)
	}
	require.NoError(t, e.h.applyFirewall(ctx, false))
	for i, url := range holds {
		assert.Eventually(t, func() bool { return strings.Contains(held(i), "fail") }, 10*time.Second, 200*time.Millisecond,
			"the connection to %s, opened before, stops with the firewall", url)
	}

	warned := func() []map[string]any {
		var out []map[string]any
		for _, w := range e.logs.FilterLevelExact(zapcore.WarnLevel).FilterMessageSnippet("removed or changed on the host").All() {
			out = append(out, w.ContextMap())
		}
		return out
	}

	// What a flush does to it: the jumps go and a chain is emptied.
	out, err := hostTool(ctx, "iptables -D DOCKER-USER -j FAMILY-HUB && iptables -D INPUT -j FAMILY-HUB-INPUT && iptables -F FAMILY-HUB")
	require.NoError(t, err, out)
	require.True(t, e.reach(main, meta), "without them the module reaches the metadata stand-in")
	e.rt.recheckFirewall(ctx)
	w := warned()
	require.Len(t, w, 1, "one recheck finds it and says so")
	assert.ElementsMatch(t, []any{"the rules of the IPv4 chain FAMILY-HUB", "the IPv4 jump from DOCKER-USER to FAMILY-HUB",
		"the IPv4 jump from INPUT to FAMILY-HUB-INPUT"}, w[0]["missing"])
	assert.False(t, e.reach(main, meta), "and puts it back")
	shown := e.show()
	assert.Contains(t, shown, "-A DOCKER-USER -j FAMILY-HUB\n")
	assert.Contains(t, shown, "-A INPUT -j FAMILY-HUB-INPUT\n")

	e.rt.recheckFirewall(ctx)
	assert.Len(t, warned(), 1, "in place, a recheck is quiet")

	// FORWARD without Docker's jump to DOCKER-USER.
	out, err = hostTool(ctx, "iptables -D FORWARD -j DOCKER-USER")
	require.NoError(t, err, out)
	require.True(t, e.reach(main, meta), "without Docker's jump nothing sends a module's traffic through the firewall")
	e.rt.recheckFirewall(ctx)
	w = warned()
	require.Len(t, w, 2)
	assert.Equal(t, []any{"Docker's IPv4 jump from FORWARD to DOCKER-USER: FAMILY-HUB is hooked into FORWARD itself"}, w[1]["missing"])
	assert.False(t, e.reach(main, meta), "FAMILY-HUB, hooked into FORWARD, blocks it")
	assert.True(t, e.reach(main, "1.1.1.1:443"), "and the internet stays open")
	out, err = hostTool(ctx, "iptables -S FORWARD")
	require.NoError(t, err, out)
	assert.Equal(t, "-A FORWARD -j FAMILY-HUB", regexp.MustCompile(`(?m)^-A FORWARD .*$`).FindString(out), out)

	// Docker's jump is back (Docker puts it back when it starts, or on a firewalld reload): FAMILY-HUB's own goes.
	out, err = hostTool(ctx, "iptables -I FORWARD 1 -j DOCKER-USER")
	require.NoError(t, err, out)
	e.rt.recheckFirewall(ctx)
	assert.Len(t, warned(), 2, "good news is no warning")
	noted := e.logs.FilterLevelExact(zapcore.InfoLevel).Filter(func(l observer.LoggedEntry) bool {
		notes, _ := l.ContextMap()["notes"].([]any)
		return len(notes) == 1 && strings.Contains(notes[0].(string), "jump from FORWARD to DOCKER-USER is back")
	})
	assert.Equal(t, 1, noted.Len(), "it is noted")
	out, err = hostTool(ctx, "iptables -S FORWARD")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "-A FORWARD -j FAMILY-HUB")
	assert.Equal(t, "-A FORWARD -j DOCKER-USER", regexp.MustCompile(`(?m)^-A FORWARD .*$`).FindString(out), out)
	assert.False(t, e.reach(main, meta))
}

// IPv6: where Docker's default bridge has IPv6 (Docker Desktop's has), a container on it, as a build step
// of Docker's own builder, reaches the host neither over IPv6 nor over IPv4, while IPv6 on the bridge keeps
// working: neighbour discovery with the gateway, and two containers of the bridge talking.
func TestIntegrationIPv6(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	gw6 := e.gatewayOf("bridge", true)
	if gw6 == "" {
		t.Skip("the default bridge has no IPv6 here")
	}
	e.standIns()
	a := e.onDefaultBridge("v6a", "serve", ":8080")
	b := e.onDefaultBridge("v6b", "serve", ":8080")
	host6 := "[" + gw6 + "]:" + hostPort
	host4 := e.gateway("bridge") + ":" + hostPort
	ep := e.inspect(b).Container.NetworkSettings.Networks["bridge"]
	require.NotNil(t, ep)
	require.True(t, ep.GlobalIPv6Address.IsValid(), "b has an IPv6 address on the bridge")
	b6 := "[" + ep.GlobalIPv6Address.String() + "]:8080"

	e.removeFirewall()
	require.True(t, e.reach(a, host6), "without the firewall the host's listener is reachable over IPv6: the target is real")
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	assert.Contains(t, e.show(), "-A FAMILY-HUB-INPUT -i docker0 -j DROP\n")
	assert.False(t, e.reach(a, host6), "the host over IPv6 is blocked")
	assert.False(t, e.reach(a, host4), "and over IPv4")
	assert.True(t, e.reach(a, b6), "two containers of the bridge still talk over IPv6")
	out, ok := e.exec(a, "/probe", "dial", host6, "6s")
	require.False(t, ok, out)
	assert.Contains(t, out, "timeout", "the connection to the gateway times out at the firewall: neighbour discovery with it works")
}

// Forged sources: a container on the default bridge has NET_RAW, as a build step of Docker's own builder
// has, and may send a packet whose source lies outside the bridge's subnet, which no source rule matches. The rules
// match the bridge too: such a packet reaches neither the host nor the metadata stand-in.
func TestIntegrationForgedSourceIsDropped(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	listener := "fh-t42-udp-" + e.tag
	e.cli("run", "-d", "--name", listener, "--label", testLabel+"="+e.tag, "--network", "host",
		"-v", probeBin+":/probe:ro", alpine, "/probe", "udp", ":"+hostUDP)
	targets := []struct{ what, addr, receiver string }{
		{"the host", e.gateway("bridge") + ":" + hostUDP, listener},
		{"the metadata stand-in", metaIP + ":" + metaUDP, e.metaName()},
	}
	send := func(nonce string) {
		for i, tg := range targets {
			out, err := dockerCLI("run", "--rm", "--label", testLabel+"="+e.tag, "--network", "bridge",
				"-v", probeBin+":/probe:ro", alpine, "/probe", "spoof", "192.0.2.77", tg.addr, nonce+"-"+strconv.Itoa(i))
			require.NoError(t, err, "%s: %s", tg.what, out)
		}
	}
	got := func(i int, nonce string) bool {
		out, _ := dockerCLI("logs", targets[i].receiver)
		return strings.Contains(out, nonce+"-"+strconv.Itoa(i))
	}
	within := func(d time.Duration, cond func() bool) bool {
		for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if cond() {
				return true
			}
		}
		return cond()
	}

	e.removeFirewall()
	before := "t42-forged-" + randHex(4)
	send(before)
	arrived := make([]bool, len(targets))
	for i, tg := range targets {
		arrived[i] = within(5*time.Second, func() bool { return got(i, before) })
		t.Logf("without the firewall a forged source reaches %s: %v", tg.what, arrived[i])
	}
	if !arrived[0] && !arrived[1] {
		t.Skip("this host drops forged sources itself (reverse-path filtering): nothing for the firewall to prove")
	}

	require.NoError(t, e.rt.Reconcile(ctx, nil))
	after := "t42-forged-" + randHex(4)
	send(after)
	for i, tg := range targets {
		if arrived[i] {
			assert.Never(t, func() bool { return got(i, after) }, 3*time.Second, 200*time.Millisecond,
				"a forged source never reaches %s", tg.what)
		}
	}
}

// On a real daemon, a recheck whose apply fails pauses the module's containers and the build network's, so
// the hub's call gets no answer and nothing starts; a recheck that works unpauses them and the module answers again.
// A module stopped while it is paused is killed at once, without the stop's grace.
func TestIntegrationFirewallDownPausesTheModules(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	m := e.probeSpec(moduleID("t42d"), []string{"serve", ":8080"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, m))
	main, bld := MainName(m.ID), "fh-t42-bld-"+e.tag
	e.cli("run", "-d", "--name", bld, "--label", testLabel+"="+e.tag, "--network", e.h.cfg.BuildNetwork, alpine, "sleep", "600")
	paused := func(name string) bool { return e.inspect(name).Container.State.Paused }
	health := "http://" + main + ":8080/healthz"
	_, ok := e.hubGet(health)
	require.True(t, ok, "the hub reaches the module")

	image, missing := e.h.cfg.FirewallImage, "fh-t42-missing:"+e.tag // a helper that cannot start: the apply fails
	e.h.cfg.FirewallImage = missing
	e.rt.recheckFirewall(ctx)
	assert.True(t, paused(main))
	assert.True(t, paused(bld), "the build network's containers too")
	_, ok = e.hubGet(health)
	assert.False(t, ok, "a paused module answers nothing")
	require.ErrorIs(t, e.rt.Start(ctx, m), errFirewallDown)

	e.h.cfg.FirewallImage = image
	e.rt.recheckFirewall(ctx)
	assert.False(t, paused(main))
	assert.False(t, paused(bld))
	_, ok = e.hubGet(health)
	assert.True(t, ok, "it answers again")

	e.h.cfg.FirewallImage = missing
	e.rt.recheckFirewall(ctx)
	require.True(t, paused(main))
	began := time.Now()
	require.NoError(t, e.rt.Stop(ctx, m))
	assert.Less(t, time.Since(began), StopGrace/2, "no stop grace")
	st := e.inspect(main).Container.State
	assert.False(t, st.Running)
	assert.Equal(t, 137, st.ExitCode, "killed")
	e.h.cfg.FirewallImage = image
}
