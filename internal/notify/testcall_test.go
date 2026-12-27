package notify

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// TestAndroidTestCallWithoutToken: a test call to an Android phone without an FCM token is answered as one to an
// iPhone without a VoIP token: 202, then the call ends no_devices and nothing is pushed. A test alert to either
// without its token is 400.
func TestAndroidTestCallWithoutToken(t *testing.T) {
	e := newAndroidEnv(t)
	android := e.device("dAlice-Android-00001", alice, false)
	android.Platform, android.Bundle, android.Name = PlatformAndroid, androidApp, DeviceAndroid
	android.VoIPToken, android.AlertToken = "", ""
	require.NoError(t, e.st.PutDevice(ctx, android))
	iphone := e.device("dAlice-iPhone-000001", alice, false)
	iphone.VoIPToken, iphone.AlertToken = "", ""
	require.NoError(t, e.st.PutDevice(ctx, iphone))
	for _, id := range []string{"dAlice-iPhone-000001", "dAlice-Android-00001"} {
		a := e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+id+"/test", map[string]any{"kind": "call"})
		require.Equal(t, http.StatusAccepted, a.code, "%s: %v", id, a.body)
		it := e.deliver(a.body["id"].(string))
		assert.Equal(t, StateDone, it.State, id)
		require.NotNil(t, it.Result, id)
		assert.Equal(t, contract.ResultNoDevices, it.Result.State, id)
		a = e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+id+"/test", map[string]any{"kind": "alert"})
		assert.Equal(t, http.StatusBadRequest, a.code, id)
		assert.Equal(t, "invalid", a.body["error"], id)
	}
	assert.Empty(t, e.relay.pushes())
}
