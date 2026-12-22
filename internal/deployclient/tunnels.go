package deployclient

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// The hub's side of the deployer's tunnel API (PUT and GET /v1/tunnels, POST /v1/tunnels/{id}/check): the hub sends a
// flat desired state, the deployer applies it and reports. The wire types are deployapi's, which the deployer speaks
// too (internal/deployer/tunnel); these are their names on the hub's side.

// CheckTimeout bounds an exit check: the deployer gives the one request through the tunnel 10 s.
const CheckTimeout = 20 * time.Second

// TunnelTypeWireGuard is the one kind of tunnel.
const TunnelTypeWireGuard = deployapi.TunnelTypeWireGuard

// TunnelState is the desired state, a full replace: every tunnel and every route.
type TunnelState = deployapi.TunnelState

// TunnelSpec is one tunnel: "hub" or "f-<16 hex>".
type TunnelSpec = deployapi.TunnelSpec

// WireGuard is a WireGuard interface and its one peer. PrivateKey and Peer.PresharedKey are secrets.
type WireGuard = deployapi.WireGuard

// WireGuardPeer is the peer of a WireGuard interface.
type WireGuardPeer = deployapi.WireGuardPeer

// TunnelRoute routes a source through a tunnel.
type TunnelRoute = deployapi.TunnelRoute

// RouteSource is what a route takes: every container of a module, or one worker.
type RouteSource = deployapi.RouteSource

// Tunnel states of the status.
const (
	TunnelApplying = deployapi.TunnelApplying
	TunnelUp       = deployapi.TunnelUp
	TunnelDown     = deployapi.TunnelDown
	TunnelError    = deployapi.TunnelError
)

// Codes of a tunnel's error in the status (TunnelStatus.Code), next to the deployer's words.
const (
	TunnelCodeAddressRefused     = deployapi.TunnelCodeAddressRefused
	TunnelCodeEndpointRefused    = deployapi.TunnelCodeEndpointRefused
	TunnelCodeEndpointUnresolved = deployapi.TunnelCodeEndpointUnresolved
	TunnelCodeError              = deployapi.TunnelCodeError
)

// Codes of a route's error in the status (RouteStatus.Code), next to the deployer's words.
const (
	RouteCodeRefused = deployapi.RouteCodeRefused
	RouteCodeError   = deployapi.RouteCodeError
)

// Route states of the status.
const (
	RoutePending = deployapi.RoutePending
	RouteTunnel  = deployapi.RouteTunnel
	RouteDirect  = deployapi.RouteDirect
	RouteBlocked = deployapi.RouteBlocked
	RouteError   = deployapi.RouteError
)

// TunnelsStatus is what the deployer reports: the generation it keeps, whether the host can run tunnels at all, and
// the state of each tunnel and route. AppliedGeneration is the generation its tunnel daemon applied last; nil when the
// deployer does not say.
type TunnelsStatus = deployapi.TunnelsStatus

// TunnelStatus is one tunnel's state.
type TunnelStatus = deployapi.TunnelStatus

// RouteStatus is one route's state.
type RouteStatus = deployapi.RouteStatus

// TunnelCheck is the answer of an exit check: one request through the tunnel to Cloudflare's trace.
type TunnelCheck = deployapi.TunnelCheck

// NullTime is a time of the status that may be absent: null, "" and the zero time all read as none.
type NullTime = deployapi.NullTime

// PutTunnels replaces the deployer's desired tunnel state and returns the generation it persisted. The body holds the
// private keys: it is never logged, here or in an error.
func (c *Client) PutTunnels(ctx context.Context, st TunnelState) (int64, error) {
	var out deployapi.TunnelAck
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
