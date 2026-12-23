//go:build integration

package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The fixtures in the Docker VM (the Linux host of the containers), as the deployer's integration tests make them:
//   - a server behind a veth of the VM, in a namespace of its own, at an address of a documentation range: the
//     workers reach it the direct way, as a site on the internet;
//   - a home router: a privileged container on a "wan" network with WireGuard, which masquerades the tunnel to the
//     VM's own uplink (the internet) and, in namespaces of its own, to a server only the tunnel reaches (the internet
//     behind the home, reporting the address it sees) and to a home LAN server. Its public address (homePub, the
//     family's WireGuard endpoint) is on its loopback and routed by the VM through its wan address: the wan is a
//     network of Docker's, which the tunnels exclude, so only an address outside it is reached through a tunnel, as a
//     home's public address on the internet is. It serves on every address it has (homePort), as a router's web
//     interface does.
const (
	toolImage = "fhi3-tool:local"
	vmLabel   = "fhi3.vm"
	homeName  = "fhi3-home"
	wanName   = "fhi3-wan"
	wanNet    = "198.51.100.0/24"
	homeIP    = "198.51.100.2"
	homePub   = "203.0.113.200"
	homePort  = "8081"
	farIP     = "203.0.113.80"
	farGW     = "203.0.113.1"
	lanIP     = "192.168.77.10"
	lanGW     = "192.168.77.1"
	// fixtureIP is the default address of a fixture behind a veth of the VM (vm fixture -ip), in its certificate.
	fixtureIP = "192.0.2.80"
	// FamilyAddr is the family tunnel's address in the profile the home hands out.
	familyAddr = "10.5.5.3/32"
)

func cmdVM(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("vm tool | fixture up|down | home up|down|peer-down|peer-up | wipe")
	}
	switch args[0] {
	case "tool":
		return buildTool(ctx)
	case "fixture":
		return vmFixture(ctx, args[1:])
	case "home":
		return vmHome(ctx, args[1:])
	case "wipe":
		return wipeVM(ctx)
	}
	return fmt.Errorf("unknown vm command %q", args[0])
}

// buildTool builds the tool image the fixtures run in: bash, iproute2, iptables and wg.
func buildTool(ctx context.Context) error {
	if _, err := docker(ctx, "image", "inspect", toolImage); err == nil {
		return nil
	}
	dir, err := os.MkdirTemp("", "fhi3-tool-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	df := "FROM alpine:3\nRUN apk add --no-cache bash iproute2 iptables wireguard-tools-wg curl git git-daemon ca-certificates\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o600); err != nil {
		return err
	}
	_, err = docker(ctx, "build", "-q", "-t", toolImage, "--label", vmLabel+"=1", dir)
	return err
}

var reFxName = regexp.MustCompile(`^[a-z][a-z0-9]{1,9}$`)

// fixtureScript runs the fixture binary in a namespace of the VM behind a veth: NAME, IP (with its prefix), GW.
const fixtureScript = `set -e
ns="fhi3$NAME"
ip netns del "$ns" 2>/dev/null || true
ip link del "fhi3$NAME" 2>/dev/null || true
ip netns add "$ns"
ip link add "fhi3$NAME" type veth peer name "fhi3${NAME}x"
ip link set "fhi3${NAME}x" netns "$ns"
ip addr add "$GW/${IP#*/}" dev "fhi3$NAME"
ip link set "fhi3$NAME" up
ip netns exec "$ns" ip addr add "$IP" dev "fhi3${NAME}x"
ip netns exec "$ns" ip link set "fhi3${NAME}x" up
ip netns exec "$ns" ip link set lo up
ip netns exec "$ns" ip route add default via "$GW"
exec ip netns exec "$ns" /fx $FX_ARGS`

func vmFixture(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("vm fixture up|down -name <name> …")
	}
	fs := flag.NewFlagSet("vm fixture", flag.ContinueOnError)
	dir := dirFlag(fs)
	name := fs.String("name", "", "the fixture's name (a-z0-9)")
	addr := fs.String("ip", fixtureIP+"/24", "its address and prefix")
	gw := fs.String("gw", "192.0.2.1", "the VM's side of the veth")
	bin := fs.String("bin", "", "a Linux binary to run there")
	fxArgs := fs.String("args", "", "its arguments")
	var env multiFlag
	fs.Var(&env, "env", "KEY=VALUE for the binary (repeatable)")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	if !reFxName.MatchString(*name) {
		return errors.New("-name must be 2-10 letters or digits")
	}
	cname := "fhi3-fx-" + *name
	switch args[0] {
	case "down":
		_, _ = docker(ctx, "rm", "-f", cname)
		_, err := hostScript(ctx, "ip link del fhi3"+*name+" 2>/dev/null || true")
		return err
	case "up":
	default:
		return fmt.Errorf("unknown vm fixture command %q", args[0])
	}
	if *bin == "" {
		return errors.New("vm fixture up needs -bin")
	}
	if err := buildTool(ctx); err != nil {
		return err
	}
	abs, err := filepath.Abs(*bin)
	if err != nil {
		return err
	}
	run := []string{"run", "-d", "--name", cname, "--label", vmLabel + "=1", "--network", "host", "--privileged",
		"-e", "NAME=" + *name, "-e", "IP=" + *addr, "-e", "GW=" + *gw, "-e", "FX_ARGS=" + *fxArgs,
		"-v", abs + ":/fx:ro", "-v", filepath.Join(*dir, "ca") + ":/ca:ro"} // /ca/server.pem and .key for HTTPS
	for _, e := range env {
		run = append(run, "-e", e)
	}
	run = append(run, "--entrypoint", "bash", toolImage, "-c", fixtureScript)
	if _, err := docker(ctx, run...); err != nil {
		return err
	}
	ip := strings.SplitN(*addr, "/", 2)[0]
	return waitHost(ctx, "curl -fsS -o /dev/null --max-time 2 http://"+ip+fixturePort(*fxArgs)+"/", 30*time.Second)
}

// fixturePort is ":<port>" of an "-addr :<port>" among the fixture's arguments, else ":80".
func fixturePort(args string) string {
	if m := regexp.MustCompile(`-addr \S*?(:\d+)`).FindStringSubmatch(args); m != nil {
		return m[1]
	}
	return ":80"
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// hostScript runs a script in the VM's own namespaces, in a privileged container on the host's network.
func hostScript(ctx context.Context, script string) (string, error) {
	if err := buildTool(ctx); err != nil {
		return "", err
	}
	return docker(ctx, "run", "--rm", "--label", vmLabel+"=1", "--network", "host", "--privileged", "--entrypoint", "bash",
		toolImage, "-c", script)
}

func waitHost(ctx context.Context, check string, within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		out, err := hostScript(ctx, check)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not ready after %s: %s", within, strings.TrimSpace(out))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// homeScript is the home router: WireGuard for the family's peer, the tunnel masqueraded to everything behind the
// home, the internet behind it through the VM (its default route stays), its public address on its loopback, its own
// service on every address it has (HOME_ARGS), and the two servers behind it.
const homeScript = `set -euo pipefail
for ns in far lan; do ip netns del $ns 2>/dev/null || true; done
ip link del wg0 2>/dev/null || true
ip link add wg0 type wireguard
wg set wg0 listen-port 51820 private-key /keys/home.key peer "$(cat /keys/family.pub)" allowed-ips "${FAMILY_IP%/*}/32"
ip addr add 10.5.5.1/24 dev wg0
ip link set wg0 mtu 1420 up
sysctl -qw net.ipv4.ip_forward=1
iptables -t nat -A POSTROUTING -s 10.5.5.0/24 ! -o wg0 -j MASQUERADE
ip addr add "$HOME_PUB/32" dev lo
ip netns add far
ip link add far0 type veth peer name far1
ip link set far1 netns far
ip addr add ` + farGW + `/24 dev far0
ip link set far0 up
ip netns exec far ip addr add ` + farIP + `/24 dev far1
ip netns exec far ip link set far1 up
ip netns exec far ip link set lo up
ip netns exec far ip route add default via ` + farGW + `
ip netns add lan
ip link add lan0 type veth peer name lan1
ip link set lan1 netns lan
ip addr add ` + lanGW + `/24 dev lan0
ip link set lan0 up
ip netns exec lan ip addr add ` + lanIP + `/24 dev lan1
ip netns exec lan ip link set lan1 up
ip netns exec lan ip link set lo up
ip netns exec lan ip route add default via ` + lanGW + `
ip netns exec far /fx $FX_ARGS &
ip netns exec lan /fx $FX_ARGS &
/fx $HOME_ARGS &
wait`

func vmHome(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("vm home up|down|peer-down|peer-up")
	}
	fs := flag.NewFlagSet("vm home", flag.ContinueOnError)
	dir := dirFlag(fs)
	bin := fs.String("bin", "", "up: a Linux binary to serve behind the home")
	fxArgs := fs.String("args", "", "up: its arguments behind the home")
	homeArgs := fs.String("home-args", "", "up: its arguments on the router itself, every address (-addr :"+homePort+")")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "down":
		_, _ = docker(ctx, "rm", "-f", homeName)
		_, _ = docker(ctx, "network", "rm", wanName)
		_, err := hostScript(ctx, "ip route del "+homePub+"/32 2>/dev/null || true")
		return err
	case "peer-down":
		_, err := docker(ctx, "exec", homeName, "ip", "link", "set", "wg0", "down")
		return err
	case "peer-up":
		_, err := docker(ctx, "exec", homeName, "ip", "link", "set", "wg0", "up")
		return err
	case "up":
	default:
		return fmt.Errorf("unknown vm home command %q", args[0])
	}
	if *bin == "" {
		return errors.New("vm home up needs -bin")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	if err := buildTool(ctx); err != nil {
		return err
	}
	keys := s.path("home")
	if _, err := os.Stat(filepath.Join(keys, "family.conf")); errors.Is(err, os.ErrNotExist) {
		if err := homeKeys(keys); err != nil {
			return err
		}
	}
	if _, err := docker(ctx, "network", "inspect", wanName); err != nil {
		if _, err := docker(ctx, "network", "create", "--label", vmLabel+"=1", "--subnet", wanNet, wanName); err != nil {
			return err
		}
	}
	abs, err := filepath.Abs(*bin)
	if err != nil {
		return err
	}
	if *homeArgs == "" {
		*homeArgs = strings.Replace(*fxArgs, fixturePort(*fxArgs), ":"+homePort, 1)
	}
	if _, err := docker(ctx, "run", "-d", "--name", homeName, "--label", vmLabel+"=1", "--privileged",
		"--network", wanName, "--ip", homeIP, "-e", "FAMILY_IP="+familyAddr, "-e", "FX_ARGS="+*fxArgs,
		"-e", "HOME_PUB="+homePub, "-e", "HOME_ARGS="+*homeArgs,
		"-v", keys+":/keys:ro", "-v", abs+":/fx:ro", "--entrypoint", "bash", toolImage, "-c", homeScript); err != nil {
		return err
	}
	// The home's public address is routed by the VM through its wan address, as the internet routes it.
	if out, err := hostScript(ctx, "ip route replace "+homePub+"/32 via "+homeIP); err != nil {
		return fmt.Errorf("the route to the home's public address: %w: %s", err, out)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, err := docker(ctx, "exec", homeName, "ip", "netns", "exec", "far", "curl", "-fsS", "-o", "/dev/null",
			"--max-time", "2", "http://"+farIP+fixturePort(*fxArgs)+"/")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			logs, _ := docker(ctx, "logs", "--tail", "30", homeName)
			return fmt.Errorf("the home router is not up: %w\n%s", err, logs)
		}
		time.Sleep(time.Second)
	}
	fmt.Printf("home router %s: public address %s:51820 (routed via %s), its own service :%s; the family's profile "+
		"is home/family.conf (never printed)\n", homeName, homePub, homeIP, homePort)
	return nil
}

// homeKeys makes the home's and the family's WireGuard keys and the profile the family uploads, all 0600.
func homeKeys(dir string) error {
	home, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fam, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	b64 := base64.StdEncoding.EncodeToString
	conf := "[Interface]\nPrivateKey = " + b64(fam.Bytes()) + "\nAddress = " + familyAddr + "\nDNS = 10.5.5.1\n\n" +
		"[Peer]\nPublicKey = " + b64(home.PublicKey().Bytes()) + "\nEndpoint = " + homePub + ":51820\n" +
		"AllowedIPs = 0.0.0.0/0\nPersistentKeepalive = 25\n"
	for name, v := range map[string]string{"home.key": b64(home.Bytes()), "family.pub": b64(fam.PublicKey().Bytes()),
		"family.conf": conf} {
		if err := writeFile(filepath.Join(dir, name), []byte(v+"\n")); err != nil {
			return err
		}
	}
	return nil
}

// wipeScript removes what the tunnels leave in the VM (their links, rules, tables, chains, IPv4's and IPv6's egress
// guards in the raw tables) and the fixtures' veths.
const wipeScript = `for l in $(ip -o link show | grep -o 'fhwg-[0-9]*' | sort -u); do ip link del "$l"; done
for l in $(ip -o link show | grep -o 'fhi3[a-z0-9]*' | grep -v 'x$' | sort -u); do ip link del "$l" 2>/dev/null || true; done
for p in 9000 9100 9200; do while ip rule del priority $p 2>/dev/null; do :; done; done
ip route del '` + homePub + `'/32 2>/dev/null || true
for n in $(seq 47001 47065); do ip route flush table $n 2>/dev/null || true; done
for t in filter mangle nat raw; do
  for h in PREROUTING POSTROUTING FORWARD OUTPUT INPUT; do while iptables -t $t -D $h -j FAMILY-HUB-TUN 2>/dev/null; do :; done; done
  iptables -t $t -F FAMILY-HUB-TUN 2>/dev/null || true; iptables -t $t -X FAMILY-HUB-TUN 2>/dev/null || true
done
for h in PREROUTING OUTPUT; do while ip6tables -t raw -D $h -j FAMILY-HUB-TUN 2>/dev/null; do :; done; done
ip6tables -t raw -F FAMILY-HUB-TUN 2>/dev/null || true; ip6tables -t raw -X FAMILY-HUB-TUN 2>/dev/null || true
true`

// wipeVM removes the hub's firewall chains and the tunnels' traces from the VM.
func wipeVM(ctx context.Context) error {
	var errs []error
	if _, err := docker(ctx, "image", "inspect", "family-hub/deployer:local"); err == nil {
		if _, err := docker(ctx, "run", "--rm", "--label", vmLabel+"=1", "--network", "host", "--cap-add", "NET_ADMIN",
			"--entrypoint", "fh-firewall", "family-hub/deployer:local", "remove"); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := hostScript(ctx, wipeScript); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
