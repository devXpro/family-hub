package notify

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

// TestFCMFollowsTheRelaysInfo: discovery's fcm (Service.FCM) is true only on a hub with pushes and an Android app,
// and stays so until the relay of Android pushes has answered GET /v1/info; then it follows that answer's fcm list.
// Without FH_PUSH_RELAY_ANDROID that is FH_PUSH_RELAY's answer, from the read the hub makes anyway: no other request.
// A failed read keeps the last good answer.
func TestFCMFollowsTheRelaysInfo(t *testing.T) {
	e := newEnv(t) // no Android app
	e.relay.info = pushrelay.Info{Envs: []string{pushrelay.EnvProduction}, FCM: []string{androidApp}}
	e.svc.refreshRelayInfo(ctx)
	assert.False(t, e.svc.FCM(), "a hub without an Android app")

	e = newAndroidEnv(t)
	assert.True(t, e.svc.FCM(), "until the relay has answered")
	// FH_PUSH_RELAY alone, an APNs-only relay (as push.devxpro.net): it lists no FCM app.
	e.relay.info = pushrelay.Info{Version: "1", Topics: []string{iosApp}, Envs: []string{pushrelay.EnvProduction}}
	e.svc.refreshRelayInfo(ctx)
	assert.Equal(t, 1, e.relay.infoReads)
	assert.False(t, e.svc.FCM(), "the relay sends to no Android app")
	assert.Equal(t, []string{pushrelay.EnvProduction}, e.svc.servedEnvs())
	e.relay.mu.Lock()
	e.relay.info.FCM = []string{"com.example.other", androidApp}
	e.relay.mu.Unlock()
	e.svc.refreshRelayInfo(ctx)
	assert.True(t, e.svc.FCM())
	e.relay.mu.Lock()
	e.relay.infoErr = errBoom
	e.relay.mu.Unlock()
	e.svc.refreshRelayInfo(ctx)
	assert.True(t, e.svc.FCM(), "the last good answer")
	e.relay.mu.Lock()
	e.relay.info, e.relay.infoErr = pushrelay.Info{FCM: []string{"com.example.other"}}, nil
	e.relay.mu.Unlock()
	e.svc.refreshRelayInfo(ctx)
	assert.False(t, e.svc.FCM(), "another app's relay")
	e.svc.refreshAndroidRelayInfo(ctx) // no FH_PUSH_RELAY_ANDROID: nothing to read
	assert.Equal(t, 4, e.relay.infoReads)

	// FH_PUSH_RELAY_ANDROID: its own answer, never FH_PUSH_RELAY's.
	e = newAndroidEnv(t)
	cfg, err := e.svc.Config.WithAndroidRelay("https://fcm-relay.example.org")
	require.NoError(t, err)
	e.svc.Config = cfg
	android := &fakeRelay{answers: map[string][]relayAnswer{}}
	e.svc.AndroidRelay = android
	e.relay.info = pushrelay.Info{Envs: []string{pushrelay.EnvProduction}}
	e.svc.refreshRelayInfo(ctx)
	assert.True(t, e.svc.FCM(), "FH_PUSH_RELAY's answer is not the Android relay's")
	assert.Zero(t, android.infoReads)
	android.info = pushrelay.Info{Version: "2", FCM: []string{androidApp}}
	e.svc.refreshAndroidRelayInfo(ctx)
	assert.True(t, e.svc.FCM())
	android.mu.Lock()
	android.infoErr = errBoom
	android.mu.Unlock()
	e.svc.refreshAndroidRelayInfo(ctx)
	assert.True(t, e.svc.FCM(), "the last good answer")
	android.mu.Lock()
	android.info, android.infoErr = pushrelay.Info{Version: "2", Topics: []string{iosApp}}, nil
	android.mu.Unlock()
	e.svc.refreshAndroidRelayInfo(ctx)
	assert.False(t, e.svc.FCM(), "a relay without FCM")
	assert.Equal(t, 3, android.infoReads)
	assert.Equal(t, 1, e.relay.infoReads)

	// Pushes off: no fcm, nothing read.
	e.svc.Config.Relay = ""
	e.svc.refreshAndroidRelayInfo(ctx)
	assert.False(t, e.svc.FCM())
	assert.Equal(t, 3, android.infoReads)
}

// TestAndroidRelayInfoOnlyWithAnAndroidApp: the hub reads FH_PUSH_RELAY_ANDROID's GET /v1/info at its start only when
// FH_APP_BUNDLES names an Android app; a hub without one never contacts that relay.
func TestAndroidRelayInfoOnlyWithAnAndroidApp(t *testing.T) {
	for _, withApp := range []bool{false, true} {
		e := newEnv(t)
		if withApp {
			e = newAndroidEnv(t)
		}
		e.svc.opts = Options{Now: e.clk.now, DispatchEvery: time.Hour, ResultsEvery: time.Hour, SyncEvery: time.Hour,
			SweepEvery: time.Hour}.withDefaults()
		cfg, err := e.svc.Config.WithAndroidRelay("https://fcm-relay.example.org")
		require.NoError(t, err)
		e.svc.Config = cfg
		android := &fakeRelay{answers: map[string][]relayAnswer{}, info: pushrelay.Info{FCM: []string{androidApp}}}
		e.svc.AndroidRelay = android
		require.NoError(t, e.svc.OnStart(ctx))
		require.Eventually(t, func() bool {
			e.relay.mu.Lock()
			defer e.relay.mu.Unlock()
			return e.relay.infoReads == 1
		}, 5*time.Second, time.Millisecond, "FH_PUSH_RELAY's info is read at the start")
		if withApp {
			require.Eventually(t, func() bool {
				android.mu.Lock()
				defer android.mu.Unlock()
				return android.infoReads == 1
			}, 5*time.Second, time.Millisecond, "the Android relay's info is read at the start")
		}
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		require.NoError(t, e.svc.OnStop(stop))
		cancel()
		android.mu.Lock()
		reads := android.infoReads
		android.mu.Unlock()
		assert.Equal(t, map[bool]int{false: 0, true: 1}[withApp], reads, "with an Android app: %v", withApp)
		assert.Equal(t, withApp, e.svc.FCM())
	}
}
