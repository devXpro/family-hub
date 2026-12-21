package tunnel

import "github.com/devXpro/family-hub/internal/deployapi"

// The wire types of PUT and GET /v1/tunnels and POST /v1/tunnels/{id}/check are deployapi's, which the hub speaks
// too (internal/deployclient); these are their names on the deployer's side. State is a type of its own over
// deployapi.TunnelState, for its validation (validate.go).

// State is the desired state of PUT /v1/tunnels: a full replace, idempotent for one generation.
type State deployapi.TunnelState

// Tunnel is one tunnel: "hub" or "f-<16 hex>" (a stable hash of a family's account id).
type Tunnel = deployapi.TunnelSpec

// WireGuard is a tunnel's WireGuard profile as the hub parsed it: never a .conf file.
type WireGuard = deployapi.WireGuard

// Peer is the far end: the family's home router, or the hub's VPN server.
type Peer = deployapi.WireGuardPeer

// Route sends a source's traffic through a tunnel.
type Route = deployapi.TunnelRoute

// Source is what a route covers: {"module": "<id>"} (every container of the module but its database) or
// {"worker": "<id>"} (one worker's /32). Any other JSON value decodes as well, as a source the deployer does not
// know, and fails alone.
type Source = deployapi.RouteSource

// ModuleSource and WorkerSource make sources.
func ModuleSource(id string) Source { return Source{Module: id} }

// WorkerSource is the source of one worker.
func WorkerSource(id string) Source { return Source{Worker: id} }

// Ack answers PUT /v1/tunnels once the state is kept.
type Ack = deployapi.TunnelAck

// Status answers GET /v1/tunnels.
type Status = deployapi.TunnelsStatus

// LinkStatus is one tunnel's state.
type LinkStatus = deployapi.TunnelStatus

// RouteStatus is one route's state, in the order of the desired state.
type RouteStatus = deployapi.RouteStatus

// Check answers POST /v1/tunnels/{id}/check: what Cloudflare's trace saw of one request through the tunnel.
type Check = deployapi.TunnelCheck
