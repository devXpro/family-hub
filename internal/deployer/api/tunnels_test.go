package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// fakeTunnels records the states it is given and answers what it is told.
type fakeTunnels struct {
	mu    sync.Mutex
	got   []tunnel.State
	err   error
	check tunnel.Check
}

func (f *fakeTunnels) PutTunnels(_ context.Context, s tunnel.State) (tunnel.Ack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, s)
	if f.err != nil {
		return tunnel.Ack{}, f.err
	}
	return tunnel.Ack{Generation: s.Generation}, nil
}

func (f *fakeTunnels) Tunnels(context.Context) tunnel.Status {
	since := time.Date(2026, 12, 21, 20, 10, 0, 0, time.UTC)
	hs := time.Date(2026, 12, 21, 20, 15, 2, 0, time.UTC)
	applied := int64(42)
	return tunnel.Status{Generation: 42, AppliedGeneration: &applied, Available: true,
		Tunnels: []tunnel.LinkStatus{{ID: "hub", Interface: "fhwg-1", State: tunnel.StateUp,
			LatestHandshake: deployapi.NullTime{Time: hs}, RxBytes: 123456, TxBytes: 65432},
			{ID: "f-0123456789abcdef", Interface: "fhwg-2", State: tunnel.StateError,
				Error: "its address 10.5.5.2 is another tunnel's already", Code: deployapi.TunnelCodeAddressRefused}},
		Routes: []tunnel.RouteStatus{{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", State: tunnel.RouteTunnel,
			Since: deployapi.NullTime{Time: since}},
			{Source: tunnel.ModuleSource("school"), Tunnel: "f-0000000000000009", State: tunnel.RouteError,
				Since: deployapi.NullTime{Time: since}, Error: `no tunnel "f-0000000000000009" in this state`,
				Code: deployapi.RouteCodeRefused}}}
}

func (f *fakeTunnels) CheckTunnel(_ context.Context, id string) (tunnel.Check, error) {
	if id != "hub" {
		return tunnel.Check{}, fmt.Errorf("tunnel %q: %w", id, core.ErrNotFound)
	}
	return f.check, nil
}

const stateBody = `{"generation": 42,
 "tunnels": [{"id": "hub", "type": "wireguard", "wireguard": {"private_key": "s3cr3t-private-key-value", "address": "10.5.5.2/32",
  "mtu": 0, "peer": {"public_key": "pub", "preshared_key": "", "endpoint": "vpn.example.net:51820", "keepalive": 25}}}],
 "routes": [{"source": {"module": "librus"}, "tunnel": "hub", "kill_switch": true, "lan": false},
  {"source": {"family": "f-1"}, "tunnel": "hub", "kill_switch": false, "lan": false}]}`

// The tunnels' endpoints (P1-interface.md) with the API's conventions: signed requests, strict bodies, the error shape.
func TestTunnelEndpoints(t *testing.T) {
	e := newEnv(t)
	ft := &fakeTunnels{check: tunnel.Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}}
	e.srv.SetTunnels(ft)

	w := e.serve(e.signed(t, http.MethodPut, "/v1/tunnels", stateBody))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"generation": 42}`, w.Body.String())
	require.Len(t, ft.got, 1)
	got := ft.got[0]
	assert.Equal(t, "s3cr3t-private-key-value", got.Tunnels[0].WireGuard.PrivateKey)
	assert.Equal(t, "module:librus", got.Routes[0].Source.Key())
	assert.Contains(t, got.Routes[1].Source.Problem(), "unknown source kind", "an unknown kind fails alone")

	w = e.serve(e.signed(t, http.MethodGet, "/v1/tunnels", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"generation": 42, "applied_generation": 42, "available": true, "reason": "",
		"tunnels": [{"id": "hub", "interface": "fhwg-1", "state": "up", "latest_handshake": "2026-12-21T20:15:02Z",
			"down_since": null, "rx_bytes": 123456, "tx_bytes": 65432, "error": ""},
			{"id": "f-0123456789abcdef", "interface": "fhwg-2", "state": "error", "latest_handshake": null,
			"down_since": null, "rx_bytes": 0, "tx_bytes": 0, "error": "its address 10.5.5.2 is another tunnel's already",
			"code": "address_refused"}],
		"routes": [{"source": {"module": "librus"}, "tunnel": "hub", "state": "tunnel", "since": "2026-12-21T20:10:00Z",
			"error": ""},
			{"source": {"module": "school"}, "tunnel": "f-0000000000000009", "state": "error",
			"since": "2026-12-21T20:10:00Z", "error": "no tunnel \"f-0000000000000009\" in this state",
			"code": "route_refused"}]}`, w.Body.String())

	w = e.serve(e.signed(t, http.MethodPost, "/v1/tunnels/hub/check", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"ok": true, "exit_ip": "203.0.113.7", "country": "PL", "colo": "WAW", "error": ""}`, w.Body.String())
	w = e.serve(e.signed(t, http.MethodPost, "/v1/tunnels/f-0123456789abcdef/check", ""))
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Refusals keep the API's error shape.
	ft.err = fmt.Errorf("%w: the tunnel hub: mtu 500 is outside 576 to 9000", tunnel.ErrInvalid)
	w = e.serve(e.signed(t, http.MethodPut, "/v1/tunnels", stateBody))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.JSONEq(t, `{"error": "invalid", "message": "invalid tunnel state: the tunnel hub: mtu 500 is outside 576 to 9000"}`,
		w.Body.String())
	ft.err = fmt.Errorf("%w: generation 41 is older than the deployer's 42", core.ErrConflict)
	w = e.serve(e.signed(t, http.MethodPut, "/v1/tunnels", stateBody))
	assert.Equal(t, http.StatusConflict, w.Code)
	var apiErr struct{ Error, Message string }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &apiErr))
	assert.Equal(t, "conflict", apiErr.Error)
	w = e.serve(e.signed(t, http.MethodPut, "/v1/tunnels", `{"generation": 1, "tunnels": [], "routes": [], "extra": 1}`))
	assert.Equal(t, http.StatusBadRequest, w.Code, "strict JSON, as every body")
	w = e.serve(httptest.NewRequest(http.MethodGet, "/v1/tunnels", nil))
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	for _, entry := range e.logs.All() {
		assert.NotContains(t, fmt.Sprint(entry.Message, entry.ContextMap()), "s3cr3t-private-key-value", "keys are never logged")
	}

	// Without a tunnel service the endpoints are unknown ones.
	e2 := newEnv(t)
	w = e2.serve(e2.signed(t, http.MethodGet, "/v1/tunnels", ""))
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.JSONEq(t, `{"error": "not_found", "message": "no such endpoint"}`, w.Body.String())
}
