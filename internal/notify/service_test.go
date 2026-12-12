package notify

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestOutboxLoops: the service polls the outbox of every running module that declares notify, one request at a
// time, stores and acknowledges the items, delivers them and reports their results; a module that goes away or stops
// is no longer polled.
func TestOutboxLoops(t *testing.T) {
	e := newEnv(t)
	e.svc.opts = Options{Now: e.clk.now, DispatchEvery: 10 * time.Millisecond, ResultsEvery: 10 * time.Millisecond,
		SyncEvery: 10 * time.Millisecond, SweepEvery: time.Hour}.withDefaults()
	e.reg.put(core.Module{ID: "photos", State: core.ModuleRunning}, contract.Manifest{ID: "photos"})
	e.reg.put(core.Module{ID: "school", State: core.ModuleStopped},
		contract.Manifest{ID: "school", Notify: []string{contract.NotifyAlert}})
	e.reg.enable(accB, "notes", true)
	e.device("dAlice-iPhone-000001", alice, false)
	e.device("dDana-iPhone-0000004", dana, false)
	e.mods.mu.Lock()
	dItem := e.item("r2", contract.NotifyAlert, dana)
	dItem.Account = string(accB)
	e.mods.outbox["notes"] = []contract.OutboxItem{e.item("r1", contract.NotifyAlert, alice), dItem}
	e.mods.mu.Unlock()

	require.NoError(t, e.svc.OnStart(ctx))
	stopped := false
	defer func() {
		if !stopped {
			_ = e.svc.OnStop(ctx)
		}
	}()
	require.Eventually(t, func() bool { return len(e.mods.gotResults()) == 2 }, 5*time.Second, 10*time.Millisecond)
	for _, r := range e.mods.gotResults() {
		assert.Equal(t, contract.ResultDelivered, r.Result.State)
	}
	e.mods.mu.Lock()
	assert.Equal(t, [][]string{{"r1", "r2"}}, e.mods.acks["notes"])
	assert.Empty(t, e.mods.acks["photos"], "no notify, no polling")
	assert.Empty(t, e.mods.acks["school"], "stopped, no polling")
	assert.Equal(t, 1, e.mods.maxFlight, "one request at a time")
	e.mods.mu.Unlock()
	e.svc.loopMu.Lock()
	assert.Len(t, e.svc.loops, 1)
	e.svc.loopMu.Unlock()

	e.reg.remove("notes")
	require.Eventually(t, func() bool {
		e.svc.loopMu.Lock()
		defer e.svc.loopMu.Unlock()
		return len(e.svc.loops) == 0
	}, 5*time.Second, 10*time.Millisecond)

	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, e.svc.OnStop(stopCtx))
	stopped = true
}

// TestOutboxLoopBacksOff: a module whose outbox fails is asked again later, with a delay that grows.
func TestOutboxLoopBacksOff(t *testing.T) {
	e := newEnv(t)
	e.mods.outboxErr = errBoom
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		e.svc.pollOutbox(lctx, "notes", rate.NewLimiter(intakeRate, intakeBurst))
		close(done)
	}()
	time.Sleep(1500 * time.Millisecond)
	cancel()
	<-done
	e.mods.mu.Lock()
	defer e.mods.mu.Unlock()
	assert.Equal(t, 2, e.mods.polls, "at once, then after 1 s; the next one 2 s later")
	assert.Len(t, e.logs.FilterMessageSnippet("does not answer").All(), 1, "logged once per outage")
}

func TestRelayKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	k1, err := LoadRelayKey(dir, nil)
	require.NoError(t, err)
	st, err := os.Stat(filepath.Join(dir, RelayKeyFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	k2, err := LoadRelayKey(dir, nil)
	require.NoError(t, err)
	assert.Equal(t, k1.Private, k2.Private, "made once, read after")
	assert.Equal(t, k1.Cap, k2.Cap, "made once, read after")
	assert.Len(t, k1.Sign([]byte("m")), 64)

	require.NoError(t, os.Chmod(filepath.Join(dir, RelayKeyFile), 0o644)) //nolint:gosec // G302: opened up on purpose
	_, err = LoadRelayKey(dir, zap.NewNop())
	require.NoError(t, err)
	st, err = os.Stat(filepath.Join(dir, RelayKeyFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "tightened")

	require.NoError(t, os.WriteFile(filepath.Join(dir, RelayKeyFile), []byte("junk"), 0o600))
	_, err = LoadRelayKey(dir, nil)
	assert.Error(t, err, "a file that is not a key stops the start")
	_, err = LoadRelayKey("", nil)
	assert.Error(t, err)
}

// TestSR1CapKeyIsItsOwnSecret (SR1-17): the key of call capabilities is a random secret of its own in call-cap.key
// (0600), not derived from push-relay.key: a new relay key keeps the capabilities, a new capability key changes them,
// and a broken file stops the start.
func TestSR1CapKeyIsItsOwnSecret(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	k, err := LoadRelayKey(dir, nil)
	require.NoError(t, err)
	require.Len(t, k.Cap, 32)
	st, err := os.Stat(filepath.Join(dir, CapKeyFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	capOf := func(k RelayKey) string {
		return New(Deps{Key: k}, Options{}).capFor("ntf_aaaaaaaaaaaaaaaa", "dDevice-0000000001")
	}
	before := capOf(k)

	require.NoError(t, os.Remove(filepath.Join(dir, RelayKeyFile)))
	k2, err := LoadRelayKey(dir, nil)
	require.NoError(t, err)
	assert.NotEqual(t, k.Private, k2.Private)
	assert.Equal(t, before, capOf(k2), "the relay key does not make the capabilities")

	require.NoError(t, os.Remove(filepath.Join(dir, CapKeyFile)))
	k3, err := LoadRelayKey(dir, nil)
	require.NoError(t, err)
	assert.Equal(t, k2.Private, k3.Private)
	assert.NotEqual(t, before, capOf(k3))

	require.NoError(t, os.Chmod(filepath.Join(dir, CapKeyFile), 0o644)) //nolint:gosec // G302: opened up on purpose
	_, err = LoadRelayKey(dir, nil)
	require.NoError(t, err)
	st, err = os.Stat(filepath.Join(dir, CapKeyFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "tightened")
	require.NoError(t, os.WriteFile(filepath.Join(dir, CapKeyFile), []byte("junk"), 0o600))
	_, err = LoadRelayKey(dir, nil)
	assert.Error(t, err, "a file that is not a key stops the start")
}

func TestParseConfig(t *testing.T) {
	c, err := ParseConfig(DefaultRelay, DefaultBundles)
	require.NoError(t, err)
	assert.True(t, c.On())
	assert.Equal(t, "com.devxpro.familyhub.watchkitapp", c.Bundles[PlatformWatchOS])
	c, err = ParseConfig("http://localhost:8099/", "ios:com.example.app")
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:8099", c.Relay, "plain http for localhost only")
	c, err = ParseConfig(" off ", "")
	require.NoError(t, err)
	assert.False(t, c.On())
	assert.Empty(t, c.Bundles[PlatformAndroid], "no default names an Android app")
	c, err = ParseConfig(DefaultRelay, DefaultBundles+", android:com.example.family_hub")
	require.NoError(t, err)
	assert.Equal(t, "com.example.family_hub", c.Bundles[PlatformAndroid])
	for _, bad := range [][2]string{
		{"ftp://push.example.com", DefaultBundles}, {"https://push.example.com?x=1", DefaultBundles},
		{"push.example.com", DefaultBundles}, {DefaultRelay, ""}, {DefaultRelay, "ios"},
		{"https://push.example.com?", DefaultBundles},
		{DefaultRelay, "android:com.example-hub.app"}, {DefaultRelay, "android:1com.example"},
		{DefaultRelay, "android:example"}, {DefaultRelay, "android:com.example.a,android:com.example.b"},
	} {
		_, err := ParseConfig(bad[0], bad[1])
		assert.Error(t, err, "%q", bad)
	}
}

// TestRelayWithAPathIsRefused (SR1-13): the client signs pushrelay.SendPath but posts to base+SendPath, so a relay
// address with a path would fail every request's signature; the setting is refused at the start instead.
func TestRelayWithAPathIsRefused(t *testing.T) {
	for _, relay := range []string{"https://example.com/push", "https://example.com/push/", "http://localhost:8099/v1"} {
		_, err := ParseConfig(relay, DefaultBundles)
		require.Error(t, err, relay)
		assert.Contains(t, err.Error(), "without a path")
	}
	c, err := ParseConfig("https://push.example.com/", DefaultBundles)
	require.NoError(t, err)
	assert.Equal(t, "https://push.example.com", c.Relay, "a bare trailing slash is the origin")
}

// TestCapabilitiesAreStable: the same call and device give the same capability after a restart with the same key,
// and different ones otherwise.
func TestCapabilitiesAreStable(t *testing.T) {
	e := newEnv(t)
	a := e.svc.capFor("ntf_aaaaaaaaaaaaaaaa", "dAlice-iPhone-000001")
	other := New(Deps{Key: RelayKey{Cap: e.svc.Key.Cap}}, Options{})
	assert.Equal(t, a, other.capFor("ntf_aaaaaaaaaaaaaaaa", "dAlice-iPhone-000001"))
	assert.NotEqual(t, a, e.svc.capFor("ntf_aaaaaaaaaaaaaaaa", "dAlice-Watch-0000001"))
	assert.NotEqual(t, a, e.svc.capFor("ntf_bbbbbbbbbbbbbbbb", "dAlice-iPhone-000001"))
	assert.False(t, bytes.Contains([]byte(a), []byte("=")), "base64url without padding")
}

// TestCredentialIsTheSessions: by default a device remembers the passkey of the session that registered it.
func TestCredentialIsTheSessions(t *testing.T) {
	s := New(Deps{}, Options{})
	v := core.Viewer{Session: core.Session{CredentialID: []byte("cred-alice")}}
	assert.Equal(t, []byte("cred-alice"), s.Credential(v))
	assert.Nil(t, s.Credential(core.Viewer{}), "an older session says nothing: the check is skipped")
}

// TestRelayAddressErrors: a relay address that answers with no refusal of the relay's own (a proxy's page) is tried
// again; the relay's 5xx too.
func TestRelayAddressErrors(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.relay.answer(phone.AlertToken, relayAnswer{err: &pushrelay.RefusalError{Status: 404}},
		relayAnswer{err: &pushrelay.RefusalError{Status: 503, Refusal: pushrelay.Refusal{Error: "x"}}}, relayAnswer{})
	ids := e.take(e.item("a1", contract.NotifyAlert, alice))
	assert.Equal(t, StatePending, e.deliver(ids[0]).State)
	e.clk.add(time.Minute)
	assert.Equal(t, StatePending, e.deliver(ids[0]).State)
	e.clk.add(time.Minute)
	assert.Equal(t, StateDone, e.deliver(ids[0]).State)
}
