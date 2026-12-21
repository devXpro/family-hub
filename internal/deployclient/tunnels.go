package deployclient

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"time"
)

// The hub's side of the deployer's tunnel API (PUT and GET /v1/tunnels, POST /v1/tunnels/{id}/check): the hub sends a
// flat desired state, the deployer applies it and reports. deployapi holds the wire types of the other calls; these
// stay here until both sides of the tunnels are merged (deployapi is frozen for agents).

// CheckTimeout bounds an exit check: the deployer gives the one request through the tunnel 10 s.
const CheckTimeout = 20 * time.Second

// TunnelTypeWireGuard is the one kind of tunnel.
const TunnelTypeWireGuard = "wireguard"

// TunnelState is the desired state, a full replace: every tunnel and every route.
type TunnelState struct {
	Generation int64         `json:"generation"`
	Tunnels    []TunnelSpec  `json:"tunnels"`
	Routes     []TunnelRoute `json:"routes"`
}

// TunnelSpec is one tunnel: "hub" or "f-<16 hex>".
type TunnelSpec struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	WireGuard *WireGuard `json:"wireguard"`
}

// WireGuard is a WireGuard interface and its one peer. PrivateKey and Peer.PresharedKey are secrets.
type WireGuard struct {
	PrivateKey string        `json:"private_key"`
	Address    string        `json:"address"` // an IPv4 CIDR
	MTU        int           `json:"mtu"`     // 0: the deployer's default
	Peer       WireGuardPeer `json:"peer"`
}

// WireGuardPeer is the peer of a WireGuard interface.
type WireGuardPeer struct {
	PublicKey    string `json:"public_key"`
	PresharedKey string `json:"preshared_key"`
	Endpoint     string `json:"endpoint"`  // host:port
	Keepalive    int    `json:"keepalive"` // 0: the deployer's default
}

// TunnelRoute routes a source through a tunnel.
type TunnelRoute struct {
	Source     RouteSource `json:"source"`
	Tunnel     string      `json:"tunnel"`
	KillSwitch bool        `json:"kill_switch"`
	LAN        bool        `json:"lan"`
}

// RouteSource is what a route takes: every container of a module or, in phase 2, one worker.
type RouteSource struct {
	Module string `json:"module,omitempty"`
	Worker string `json:"worker,omitempty"`
}

// Tunnel states of the status.
const (
	TunnelApplying = "applying"
	TunnelUp       = "up"
	TunnelDown     = "down"
	TunnelError    = "error"
)

// Route states of the status.
const (
	RoutePending = "pending"
	RouteTunnel  = "tunnel"
	RouteDirect  = "direct"
	RouteBlocked = "blocked"
	RouteError   = "error"
)

// TunnelsStatus is what the deployer reports: the generation it keeps, whether the host can run tunnels at all, and
// the state of each tunnel and route. AppliedGeneration, an optional addition of the deployer, is the generation its
// tunnel daemon applied last; nil when the deployer does not say.
type TunnelsStatus struct {
	Generation        int64          `json:"generation"`
	AppliedGeneration *int64         `json:"applied_generation,omitempty"`
	Available         bool           `json:"available"`
	Reason            string         `json:"reason"`
	Tunnels           []TunnelStatus `json:"tunnels"`
	Routes            []RouteStatus  `json:"routes"`
}

// TunnelStatus is one tunnel's state.
type TunnelStatus struct {
	ID              string   `json:"id"`
	Interface       string   `json:"interface"`
	State           string   `json:"state"`
	LatestHandshake NullTime `json:"latest_handshake"`
	DownSince       NullTime `json:"down_since"`
	RxBytes         int64    `json:"rx_bytes"`
	TxBytes         int64    `json:"tx_bytes"`
	Error           string   `json:"error"`
}

// RouteStatus is one route's state.
type RouteStatus struct {
	Source RouteSource `json:"source"`
	Tunnel string      `json:"tunnel"`
	State  string      `json:"state"`
	Since  NullTime    `json:"since"`
	Error  string      `json:"error"`
}

// TunnelCheck is the answer of an exit check: one request through the tunnel to Cloudflare's trace.
type TunnelCheck struct {
	OK      bool   `json:"ok"`
	ExitIP  string `json:"exit_ip"`
	Country string `json:"country"`
	Colo    string `json:"colo"`
	Error   string `json:"error"`
}

// NullTime is a time of the status that may be absent: null, "" and the zero time all read as none.
type NullTime struct{ time.Time }

// UnmarshalJSON reads null, "" or an RFC 3339 time.
func (t *NullTime) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte(`""`)) {
		t.Time = time.Time{}
		return nil
	}
	return t.Time.UnmarshalJSON(b)
}

// MarshalJSON writes null for no time.
func (t NullTime) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	return t.Time.MarshalJSON()
}

// PutTunnels replaces the deployer's desired tunnel state and returns the generation it persisted. The body holds the
// private keys: it is never logged, here or in an error.
func (c *Client) PutTunnels(ctx context.Context, st TunnelState) (int64, error) {
	var out struct {
		Generation int64 `json:"generation"`
	}
	err := c.do(ctx, http.MethodPut, "/v1/tunnels", st, &out, DefaultTimeout)
	return out.Generation, err
}

// Tunnels reads the tunnel status.
func (c *Client) Tunnels(ctx context.Context) (TunnelsStatus, error) {
	var out TunnelsStatus
	return out, c.do(ctx, http.MethodGet, "/v1/tunnels", nil, &out, DefaultTimeout)
}

// CheckTunnel asks the deployer for one request through tunnel id to see where its traffic comes out.
func (c *Client) CheckTunnel(ctx context.Context, id string) (TunnelCheck, error) {
	var out TunnelCheck
	return out, c.do(ctx, http.MethodPost, "/v1/tunnels/"+url.PathEscape(id)+"/check", nil, &out, CheckTimeout)
}
