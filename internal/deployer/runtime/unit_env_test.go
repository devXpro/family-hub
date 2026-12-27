package runtime

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// uenv is a Runtime over the fake Docker. The deployer reaches a container only when they share a network, as
// in a stack, and every module answers its health check unless it is marked sick.
type uenv struct {
	t     *testing.T
	stack string
	d     *fakeDocker
	h     *Host
	rt    *Runtime
	logs  *observer.ObservedLogs // what the Host and the Runtime logged

	mu       sync.Mutex
	sick     map[string]bool // main containers whose health check fails
	notReady map[string]int  // containers that refuse that many more dials (a database that starts); <0: every one
	notPre   map[string]int  // the same for every container whose name starts with the key (a sandbox's)
	dials    []string        // the addresses dialed, in order
	onDial   func(host string)
}

const selfName = "fh-deployer"

func newUnit(t *testing.T, edit ...func(*Config)) *uenv {
	t.Helper()
	u := &uenv{t: t, stack: t.TempDir(), d: newFakeDocker(), sick: map[string]bool{}, notReady: map[string]int{},
		notPre: map[string]int{}}
	keys := filepath.Join(u.stack, "data", "hub", "keys")
	require.NoError(t, os.MkdirAll(keys, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), testJWKS(1), 0o644)) //nolint:gosec // G306: public keys
	u.d.addSelf(selfName, "sha256:deployer-image", "/srv/stack", "/stack",
		"nameserver 127.0.0.11\n# ExtServers: [host(192.168.65.7)]\n")
	u.d.addNetwork("bridge", "172.17.0.0/16", nil, false)
	u.d.setBridge("bridge", "docker0", "")
	u.d.addContainer("fh-hub", nil, "fh-edge")
	u.d.addImage("sha256:deployer-image", "0")
	u.d.output["fh-firewall-"] = "fh-firewall: applied (nft) for 10.231.0.0/16 172.17.0.0/16\n"
	u.d.exitCode["fh-firewall-"] = 0 // the helper is done as soon as it starts
	// Docker Desktop's default bridge asks the resolver the deployer's DNS goes to anyway.
	u.d.output["fh-dns-probe-"] = "nameserver 192.168.65.7\n"
	u.d.exitCode["fh-dns-probe-"] = 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _, _ := strings.Cut(r.Host, ":")
		u.mu.Lock()
		sick := u.sick[name]
		u.mu.Unlock()
		if r.URL.Path != "/healthz" || sick || !u.d.isRunning(name) { // a dead container answers nothing
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	dial := func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if !u.shareNetwork(selfName, host) || u.refuse(addr) {
			return nil, &net.OpError{Op: "dial", Err: errFake}
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	cfg := Config{
		StackDir: u.stack, StackMount: "/stack", Issuer: "https://hub.example", Hub: "fh-hub", Self: selfName,
		Dial: dial, SuperviseEvery: -1, HealthTimeout: 3 * time.Second,
	}
	for _, e := range edit {
		e(&cfg)
	}
	core, logs := observer.New(zapcore.DebugLevel)
	h, err := NewHost(cfg, u.d, zap.New(core))
	require.NoError(t, err)
	h.needRoot = false // the fake Docker never reads the files' owners; TestPrepareNeedsRootOnLinux checks the guard
	u.h, u.rt, u.logs = h, New(h, zap.New(core)), logs
	t.Cleanup(u.rt.Close)
	return u
}

// shareNetwork tells whether two containers sit on a common network.
func (u *uenv) shareNetwork(a, b string) bool {
	u.d.mu.Lock()
	defer u.d.mu.Unlock()
	ca, cb := u.d.containerLocked(a), u.d.containerLocked(b)
	if ca == nil || cb == nil {
		return false
	}
	for n := range ca.nets {
		if _, ok := cb.nets[n]; ok {
			return true
		}
	}
	return false
}

// refuse records a dial of addr and tells whether its host refuses it (notReady, notPre).
func (u *uenv) refuse(addr string) bool {
	host, _, _ := net.SplitHostPort(addr)
	u.mu.Lock()
	u.dials = append(u.dials, addr)
	on := u.onDial
	if _, ok := u.notReady[host]; !ok {
		for prefix, n := range u.notPre {
			if strings.HasPrefix(host, prefix) {
				u.notReady[host] = n
			}
		}
	}
	left := u.notReady[host]
	if left > 0 {
		u.notReady[host] = left - 1
	}
	u.mu.Unlock()
	if on != nil {
		on(host)
	}
	return left != 0
}

// setNotReady makes container name refuse its next n dials; n < 0: all of them.
func (u *uenv) setNotReady(name string, n int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.notReady[name] = n
}

// notReadyPrefix makes every container whose name starts with prefix refuse its first n dials; n < 0: all of them.
func (u *uenv) notReadyPrefix(prefix string, n int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.notPre[prefix] = n
}

// dialsTo counts the dials of host.
func (u *uenv) dialsTo(host string) int {
	return len(u.dialed(host))
}

// dialed returns the addresses of host that were dialed.
func (u *uenv) dialed(host string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []string
	for _, d := range u.dials {
		if h, _, _ := net.SplitHostPort(d); h == host {
			out = append(out, d)
		}
	}
	return out
}

func (u *uenv) setSick(name string, sick bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sick[name] = sick
}

// module returns a spec whose image exists in the fake, run by a numeric user and labeled as the deployer's build
// labels it.
func (u *uenv) module(id, commitChar string, edit func(*contract.Manifest)) jobs.Spec {
	s := spec(id, edit)
	s.Commit = strings.Repeat(commitChar, 40)
	s.Image = "fh-mod-" + id + ":" + s.Commit[:12]
	u.d.addImage(s.Image, "65532:65532")
	u.labelImage(s)
	return s
}

// labelImage gives s's image the labels of s's module and commit.
func (u *uenv) labelImage(s jobs.Spec) {
	u.d.labelImage(s.Image, map[string]string{LabelModule: s.ID, LabelCommit: s.Commit})
}

// logged returns the messages logged at level.
func (u *uenv) logged(level zapcore.Level) []string {
	var out []string
	for _, e := range u.logs.FilterLevelExact(level).All() {
		out = append(out, e.Message)
	}
	return out
}

// memLog is a jobs.Log in memory.
type memLog struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	redacted []string
}

func (l *memLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *memLog) Redact(values ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.redacted = append(l.redacted, values...)
}

func (l *memLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// countCalls counts the fake's calls with a prefix.
func (u *uenv) countCalls(prefix string) int {
	n := 0
	for _, c := range u.d.Calls() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}
