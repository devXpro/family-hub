package deployapi

import (
	"bytes"
	"encoding/json"
	"time"
)

// The WireGuard tunnels of the hub ⇄ deployer API (docs/SECURITY.md §5, "Tunnels"): PUT /v1/tunnels replaces the
// desired state, GET /v1/tunnels reports it, POST /v1/tunnels/{id}/check runs one exit check. The hub
// (internal/deployclient) and the deployer (internal/deployer/tunnel) both speak these types. The tunnels add them
// and change none of the package's others.

// TunnelTypeWireGuard is the one kind of tunnel.
const TunnelTypeWireGuard = "wireguard"

// The most tunnels (the hub's counts) and routes a deployer takes in one desired state: it refuses a bigger one as a
// whole, so the hub keeps its state within them.
const (
	MaxTunnels = 64
	MaxRoutes  = 4096
)

// The kinds of a route's source.
const (
	SourceModule = "module" // every container of a module but its database: its /24
	SourceWorker = "worker" // one worker: its /32
)

// TunnelState is the desired state of PUT /v1/tunnels: a full replace, idempotent for one generation.
type TunnelState struct {
	// Generation is set by the hub and only grows; the deployer keeps the last one it accepted.
	Generation int64         `json:"generation"`
	Tunnels    []TunnelSpec  `json:"tunnels"`
	Routes     []TunnelRoute `json:"routes"`
}

// TunnelSpec is one tunnel: "hub" or "f-<16 hex>" (a stable hash of a family's account id, never the id itself).
type TunnelSpec struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"` // only TunnelTypeWireGuard
	WireGuard *WireGuard `json:"wireguard,omitempty"`
}

// WireGuard is a tunnel's WireGuard profile as the hub parsed it, never a .conf file. PrivateKey and
// Peer.PresharedKey are secrets: write-only, kept by the deployer in 0600 files, never returned or logged.
type WireGuard struct {
	PrivateKey string        `json:"private_key"` // base64
	Address    string        `json:"address"`     // an IPv4 CIDR, e.g. 10.5.5.2/32
	MTU        int           `json:"mtu"`         // 0: the deployer's default (1420)
	Peer       WireGuardPeer `json:"peer"`
}

// WireGuardPeer is the far end: a family's home router, or the hub's VPN server.
type WireGuardPeer struct {
	PublicKey    string `json:"public_key"`
	PresharedKey string `json:"preshared_key"` // "" for none
	Endpoint     string `json:"endpoint"`      // host:port, a hostname or an IPv4 literal
	Keepalive    int    `json:"keepalive"`     // seconds; 0: the deployer's default (25)
}

// TunnelRoute sends a source's traffic through a tunnel. A worker's route is one of these too (WorkerRoute).
type TunnelRoute struct {
	Source     RouteSource `json:"source"`
	Tunnel     string      `json:"tunnel"`
	KillSwitch bool        `json:"kill_switch"` // on: pinned to the tunnel, the traffic fails while it is down
	LAN        bool        `json:"lan"`         // private destinations allowed, only out of this tunnel's interface
}

// RouteSource is what a route covers: {"module": "<id>"} or {"worker": "<id>"}. Any other JSON value decodes as
// well, as a source of an unknown kind: such a route fails alone, never the whole state, and the deployer echoes it
// back in its status as it came.
type RouteSource struct {
	Module string
	Worker string
	// raw is the value as it came, kept only for a source that cannot be used, to echo it back.
	raw json.RawMessage
	// problem says why the source cannot be used; "" for a module or worker source.
	problem string
}

// maxRawSource caps what is kept of a source of an unknown kind, to echo it back.
const maxRawSource = 1024

// Kind is SourceModule, SourceWorker or "" for a source that cannot be used.
func (s RouteSource) Kind() string {
	switch {
	case s.problem != "":
		return ""
	case s.Module != "":
		return SourceModule
	case s.Worker != "":
		return SourceWorker
	}
	return ""
}

// Key is the source as one string, "module:<id>" or "worker:<id>"; "" for a source that cannot be used.
func (s RouteSource) Key() string {
	switch s.Kind() {
	case SourceModule:
		return SourceModule + ":" + s.Module
	case SourceWorker:
		return SourceWorker + ":" + s.Worker
	}
	return ""
}

// Problem says why the source cannot be used; "" when it can.
func (s RouteSource) Problem() string {
	if s.problem == "" && s.Module == "" && s.Worker == "" {
		return "the source names no module and no worker"
	}
	return s.problem
}

// UnmarshalJSON takes any JSON value: an object with exactly one known key and a string value is a source, anything
// else a source of an unknown kind (Problem says so). It never fails, so one route the deployer does not understand
// leaves the rest of the state alone.
func (s *RouteSource) UnmarshalJSON(data []byte) error {
	*s = RouteSource{}
	defer func() {
		if s.Kind() == "" && len(data) <= maxRawSource {
			s.raw = append(json.RawMessage(nil), data...)
		}
	}()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		s.problem = "a source is a JSON object such as {\"module\": \"<id>\"}"
		return nil
	}
	if len(fields) != 1 {
		s.problem = "a source names exactly one module or worker"
		return nil
	}
	for key, value := range fields {
		var id string
		if err := json.Unmarshal(value, &id); err != nil {
			s.problem = "the " + quoteKey(key) + " of a source is not a string"
			return nil
		}
		switch key {
		case SourceModule:
			s.Module = id
		case SourceWorker:
			s.Worker = id
		default:
			s.problem = "unknown source kind " + quoteKey(key) + ": this deployer routes modules and workers"
		}
	}
	return nil
}

// quoteKey quotes a key of the JSON for a message, cut short.
func quoteKey(k string) string {
	if len(k) > 32 {
		k = k[:32] + "…"
	}
	b, _ := json.Marshal(k)
	return string(b)
}

// MarshalJSON writes a module or worker source as {"<kind>": "<id>"}, and a source that cannot be used as it came.
func (s RouteSource) MarshalJSON() ([]byte, error) {
	switch {
	case s.problem == "" && s.Module != "":
		return json.Marshal(map[string]string{SourceModule: s.Module})
	case s.problem == "" && s.Worker != "":
		return json.Marshal(map[string]string{SourceWorker: s.Worker})
	case len(s.raw) > 0 && json.Valid(s.raw):
		var out bytes.Buffer
		if err := json.Compact(&out, s.raw); err == nil {
			return out.Bytes(), nil
		}
	}
	return []byte("{}"), nil
}

// TunnelAck answers PUT /v1/tunnels once the state is kept.
type TunnelAck struct {
	Generation int64 `json:"generation"`
}

// The states of a tunnel in the status.
const (
	TunnelApplying = "applying" // just configured, no handshake yet
	TunnelUp       = "up"       // a handshake within the last 180 s
	TunnelDown     = "down"     // none for 180 s, or none since it was configured plus a grace
	TunnelError    = "error"    // it could not be configured
)

// The codes of a tunnel's error in the status (TunnelStatus.Code), next to its words (Error), which a deployer may
// change: what refused or failed it. A hub shows a family the code's own text, never the deployer's words.
const (
	TunnelCodeAddressRefused     = "address_refused"     // the host may not take the tunnel's address
	TunnelCodeEndpointRefused    = "endpoint_refused"    // a family's peer is no public address
	TunnelCodeEndpointUnresolved = "endpoint_unresolved" // the peer's host name does not resolve
	TunnelCodeError              = "tunnel_error"        // anything else: the kernel, the daemon, the host
)

// The codes of a route's error in the status (RouteStatus.Code), next to its words.
const (
	RouteCodeRefused = "route_refused" // the deployer cannot use the route: its source, or its tunnel is not in the state
	RouteCodeError   = "route_error"   // anything else
)

// The states of a route in the status.
const (
	RoutePending = "pending" // the module (or worker) does not run yet, or its rules are not applied yet
	RouteTunnel  = "tunnel"  // its traffic goes through the tunnel
	RouteDirect  = "direct"  // the tunnel is down and the kill switch off: the server's own line
	RouteBlocked = "blocked" // the tunnel is down and the kill switch on: the traffic fails
	RouteError   = "error"
)

// TunnelsStatus answers GET /v1/tunnels: the generation the deployer keeps, whether the host can run tunnels at
// all, and the state of each tunnel and route (in the order of the desired state).
type TunnelsStatus struct {
	// Generation is the last desired state the deployer accepted (and keeps).
	Generation int64 `json:"generation"`
	// AppliedGeneration, optional, is the generation the tunnel daemon applied last; nil when a deployer does not
	// say.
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
	// Code is what Error is, one of the TunnelCode* values; "" without an error, and absent from a deployer before
	// the codes (a hub sorts the words then).
	Code string `json:"code,omitempty"`
}

// RouteStatus is one route's state.
type RouteStatus struct {
	Source RouteSource `json:"source"`
	Tunnel string      `json:"tunnel"`
	State  string      `json:"state"`
	Since  NullTime    `json:"since"` // when its state last changed
	Error  string      `json:"error"`
	Code   string      `json:"code,omitempty"` // what Error is: RouteCodeRefused or RouteCodeError; "" without one
}

// TunnelCheck answers POST /v1/tunnels/{id}/check: what Cloudflare's trace saw of one request through the tunnel.
type TunnelCheck struct {
	OK      bool   `json:"ok"`
	ExitIP  string `json:"exit_ip"`
	Country string `json:"country"`
	Colo    string `json:"colo"`
	Error   string `json:"error"`
}

// NullTime is a time of the status that may be absent: null, "" and the zero time all read as none.
type NullTime struct{ time.Time }

// NullTimeOf is t, or none for nil.
func NullTimeOf(t *time.Time) NullTime {
	if t == nil {
		return NullTime{}
	}
	return NullTime{Time: *t}
}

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
