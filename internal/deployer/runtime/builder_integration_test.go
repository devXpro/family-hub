//go:build integration

package runtime

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fetch builds "ADD url" on the module builder with the bare buildx CLI, past the deployer's own static checks,
// which refuse remote ADD sources: what is left between the build and url is the network. Nothing
// is exported.
func fetch(t *testing.T, builder, url string) (string, bool) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\nADD "+url+" /fetched\n"), 0o600); err != nil {
		return err.Error(), false
	}
	out, err := dockerCLI("buildx", "build", "--builder", builder, "--progress=plain", "--output", "type=cacheonly", dir)
	return out, err == nil
}

// A fetch through the module builder, a BuildKit container on the build network. BuildKit fetches ADD
// sources, git sources and base images itself; on the build network those fetches leave from an address of the
// pool, which the firewall covers like a module's traffic. Without the firewall the host's own listener (through
// the network's gateway) and the metadata stand-in are reachable, so the targets are real; with it neither is, and
// the internet stays open. The builder's 127.0.0.1 is its own, never the host's: an ADD of http://127.0.0.1
// fails either way.
func TestIntegrationBuilderOnTheBuildNetwork(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	require.NoError(t, e.rt.Reconcile(ctx, nil), "the firewall is applied")
	require.NoError(t, e.moduleBuilder().Ready(ctx), "the module builder runs on the build network the runtime made")
	bk := e.builderName()
	// A blocked dial lasts as long as the kernel retries its SYN, about two minutes by default; the test's own
	// builder gives up after two retries.
	out, ok := e.exec(bk, "sysctl", "-w", "net.ipv4.tcp_syn_retries=2")
	require.True(t, ok, out)
	gw := e.gateway(e.h.cfg.BuildNetwork)
	host := func() string { return "http://" + gw + ":" + hostPort + "/?t42=" + randHex(4) }
	meta := func() string { return "http://" + metaIP + "/?t42=" + randHex(4) }
	loopback := "http://127.0.0.1:" + hostPort + "/"

	started := time.Now()
	urls := []string{host(), meta(), loopback}
	outs, oks := make([]string, len(urls)), make([]bool, len(urls))
	var wg sync.WaitGroup
	for i, url := range urls {
		wg.Go(func() { outs[i], oks[i] = fetch(t, bk, url) })
	}
	wg.Wait()
	t.Logf("the blocked fetches took %s", time.Since(started).Round(time.Second))
	assert.False(t, oks[0], "with the firewall ADD cannot fetch from the host\n%s", outs[0])
	assert.False(t, oks[1], "nor from the metadata stand-in\n%s", outs[1])
	assert.False(t, oks[2], "nor from the host's loopback\n%s", outs[2])
	out, ok = fetch(t, bk, "https://1.1.1.1/")
	assert.True(t, ok, "the internet stays open to builds\n%s", out)

	e.removeFirewall()
	out, ok = fetch(t, bk, host())
	assert.True(t, ok, "without the firewall the host's listener is reachable from the build network: the target is real\n%s", out)
	out, ok = fetch(t, bk, meta())
	assert.True(t, ok, "and so is the metadata stand-in\n%s", out)
	out, ok = fetch(t, bk, loopback)
	assert.False(t, ok, "the builder's loopback is its own: the host's listener is never there\n%s", out)
}
