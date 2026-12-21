package deployclient

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTunnels: the three tunnel calls, their targets and bodies exactly as P1's interface writes them, and their
// answers read back, a missing time as none.
func TestTunnels(t *testing.T) {
	c, f := serve(t)
	ctx := t.Context()
	set := func(answer string) {
		f.mu.Lock()
		f.status, f.answer = http.StatusOK, answer
		f.mu.Unlock()
	}

	set(`{"generation": 42}`)
	st := TunnelState{Generation: 42, Tunnels: []TunnelSpec{{ID: "hub", Type: TunnelTypeWireGuard,
		WireGuard: &WireGuard{PrivateKey: "cHJpdg==", Address: "10.66.0.2/32", Peer: WireGuardPeer{PublicKey: "cHVi",
			Endpoint: "vpn.example.net:51820", Keepalive: 25}}}},
		Routes: []TunnelRoute{{Source: RouteSource{Module: "portal"}, Tunnel: "hub", KillSwitch: true}}}
	gen, err := c.PutTunnels(ctx, st)
	require.NoError(t, err)
	assert.EqualValues(t, 42, gen)
	got := f.last()
	assert.Equal(t, "PUT", got.method)
	assert.Equal(t, "/v1/tunnels", got.target)
	assert.JSONEq(t, `{"generation":42,"tunnels":[{"id":"hub","type":"wireguard","wireguard":{"private_key":"cHJpdg==",`+
		`"address":"10.66.0.2/32","mtu":0,"peer":{"public_key":"cHVi","preshared_key":"","endpoint":"vpn.example.net:51820",`+
		`"keepalive":25}}}],"routes":[{"source":{"module":"portal"},"tunnel":"hub","kill_switch":true,"lan":false}]}`,
		got.body)

	set(`{"generation":42,"available":true,"reason":"","tunnels":[{"id":"hub","interface":"fhwg-1","state":"up",` +
		`"latest_handshake":"2026-12-21T20:15:02Z","down_since":null,"rx_bytes":123456,"tx_bytes":65432,"error":""},` +
		`{"id":"f-0123456789abcdef","state":"applying","latest_handshake":"","down_since":"0001-01-01T00:00:00Z"}],` +
		`"routes":[{"source":{"module":"portal"},"tunnel":"hub","state":"tunnel","since":"2026-12-21T20:10:00Z",` +
		`"error":""},{"source":{"worker":"w-1"},"tunnel":"f-0123456789abcdef","state":"pending","since":null}]}`)
	status, err := c.Tunnels(ctx)
	require.NoError(t, err)
	assert.Equal(t, "GET", f.last().method)
	assert.Equal(t, "/v1/tunnels", f.last().target)
	assert.EqualValues(t, 42, status.Generation)
	assert.True(t, status.Available)
	require.Len(t, status.Tunnels, 2)
	assert.Equal(t, time.Date(2026, 12, 21, 20, 15, 2, 0, time.UTC), status.Tunnels[0].LatestHandshake.UTC())
	assert.True(t, status.Tunnels[0].DownSince.IsZero())
	assert.True(t, status.Tunnels[1].LatestHandshake.IsZero(), `"" is no time`)
	assert.True(t, status.Tunnels[1].DownSince.IsZero(), "the zero time is no time")
	require.Len(t, status.Routes, 2)
	assert.Equal(t, RouteSource{Worker: "w-1"}, status.Routes[1].Source)
	assert.Equal(t, RouteTunnel, status.Routes[0].State)

	raw, err := json.Marshal(status.Tunnels[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"down_since":null`)

	set(`{"ok":true,"exit_ip":"203.0.113.7","country":"PL","colo":"WAW","error":""}`)
	check, err := c.CheckTunnel(ctx, "f-0123456789abcdef")
	require.NoError(t, err)
	assert.Equal(t, TunnelCheck{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}, check)
	assert.Equal(t, "POST", f.last().method)
	assert.Equal(t, "/v1/tunnels/f-0123456789abcdef/check", f.last().target)
	assert.Empty(t, f.last().body)
}
