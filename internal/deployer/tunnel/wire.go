package tunnel

import (
	"bytes"
	"encoding/json"
	"time"
)

// State is the desired state of PUT /v1/tunnels: a full replace, idempotent for one generation.
type State struct {
	// Generation is set by the hub and only grows; the deployer keeps the last one it accepted.
	Generation int64    `json:"generation"`
	Tunnels    []Tunnel `json:"tunnels"`
	Routes     []Route  `json:"routes"`
}

// Tunnel is one tunnel: "hub" or "f-<16 hex>" (a stable hash of a family's account id).
type Tunnel struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"` // only "wireguard"
	WireGuard *WireGuard `json:"wireguard,omitempty"`
}

// WireGuard is a tunnel's WireGuard profile as the hub parsed it: never a .conf file.
type WireGuard struct {
	PrivateKey string `json:"private_key"` // base64; write-only: kept in a 0600 file, never returned or logged
	Address    string `json:"address"`     // IPv4 CIDR, e.g. 10.5.5.2/32
	MTU        int    `json:"mtu"`         // 0 is DefaultMTU
	Peer       Peer   `json:"peer"`
}

// Peer is the far end: the family's home router, or the hub's VPN server.
type Peer struct {
	PublicKey    string `json:"public_key"`
	PresharedKey string `json:"preshared_key"` // "" for none; write-only like the private key
	Endpoint     string `json:"endpoint"`      // host:port, a hostname or an IPv4 literal
	Keepalive    int    `json:"keepalive"`     // seconds; 0 is DefaultKeepalive
}

// Route sends a source's traffic through a tunnel.
type Route struct {
	Source     Source `json:"source"`
	Tunnel     string `json:"tunnel"`
	KillSwitch bool   `json:"kill_switch"` // on: pinned to the tunnel, the traffic fails while it is down
	LAN        bool   `json:"lan"`         // private destinations allowed, only out of this tunnel's interface
}

// Source is what a route covers: {"module": "<id>"} (every container of the module but its database) or
// {"worker": "<id>"} (one worker's /32, phase 2). Any other JSON value decodes as well, as a source the deployer does
// not know: P1-interface.md wants such a route to fail alone, never the whole state.
type Source struct {
	Module string
	Worker string
	// raw is the value as it came, echoed back in the status for a source of an unknown kind.
	raw json.RawMessage
	// problem says why the deployer cannot use the source; "" for a module or worker source.
	problem string
}

// maxRawSource caps what is kept of a source the deployer does not know, to echo it back.
const maxRawSource = 1024

// ModuleSource and WorkerSource make sources.
func ModuleSource(id string) Source { return Source{Module: id} }

// WorkerSource is the source of one worker.
func WorkerSource(id string) Source { return Source{Worker: id} }

// Kind is KindModule, KindWorker or "" for a source the deployer does not know.
func (s Source) Kind() string {
	switch {
	case s.problem != "":
		return ""
	case s.Module != "":
		return KindModule
	case s.Worker != "":
		return KindWorker
	}
	return ""
}

// Key is the source as one string, "module:<id>" or "worker:<id>"; "" for a source the deployer does not know.
func (s Source) Key() string {
	switch s.Kind() {
	case KindModule:
		return KindModule + ":" + s.Module
	case KindWorker:
		return KindWorker + ":" + s.Worker
	}
	return ""
}

// Problem says why the source cannot be used; "" when it can.
func (s Source) Problem() string {
	if s.problem == "" && s.Module == "" && s.Worker == "" {
		return "the source names no module and no worker"
	}
	return s.problem
}

// UnmarshalJSON takes any JSON value: an object with exactly one known key and a string value is a source, anything
// else a source of an unknown kind (Problem says so). It never fails, so one route the deployer does not understand
// leaves the rest of the state alone.
func (s *Source) UnmarshalJSON(data []byte) error {
	*s = Source{}
	if len(data) <= maxRawSource {
		s.raw = append(json.RawMessage(nil), data...)
	}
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
		case KindModule:
			s.Module = id
		case KindWorker:
			s.Worker = id
		default:
			s.problem = "unknown source kind " + quoteKey(key) + ": this deployer routes modules and workers"
		}
	}
	return nil
}

// quoteKey quotes a key of the hub's JSON for a message, cut short.
func quoteKey(k string) string {
	if len(k) > 32 {
		k = k[:32] + "…"
	}
	b, _ := json.Marshal(k)
	return string(b)
}

// MarshalJSON writes a module or worker source as {"<kind>": "<id>"}, and a source of an unknown kind as it came.
func (s Source) MarshalJSON() ([]byte, error) {
	switch {
	case s.problem == "" && s.Module != "":
		return json.Marshal(map[string]string{KindModule: s.Module})
	case s.problem == "" && s.Worker != "":
		return json.Marshal(map[string]string{KindWorker: s.Worker})
	case len(s.raw) > 0 && json.Valid(s.raw):
		var out bytes.Buffer
		if err := json.Compact(&out, s.raw); err == nil {
			return out.Bytes(), nil
		}
	}
	return []byte("{}"), nil
}

// Ack answers PUT /v1/tunnels once the state is kept.
type Ack struct {
	Generation int64 `json:"generation"`
}

// Status answers GET /v1/tunnels.
type Status struct {
	// Generation is the last desired state the deployer accepted (and keeps).
	Generation int64 `json:"generation"`
	// AppliedGeneration is the generation of the last state the tunnel daemon applied; optional (an addition to
	// P1-interface.md).
	AppliedGeneration int64         `json:"applied_generation"`
	Available         bool          `json:"available"`
	Reason            string        `json:"reason"`
	Tunnels           []LinkStatus  `json:"tunnels"`
	Routes            []RouteStatus `json:"routes"`
}

// LinkStatus is one tunnel's state.
type LinkStatus struct {
	ID              string     `json:"id"`
	Interface       string     `json:"interface"`
	State           string     `json:"state"`
	LatestHandshake *time.Time `json:"latest_handshake"`
	DownSince       *time.Time `json:"down_since"`
	RxBytes         int64      `json:"rx_bytes"`
	TxBytes         int64      `json:"tx_bytes"`
	Error           string     `json:"error"`
}

// RouteStatus is one route's state, in the order of the desired state.
type RouteStatus struct {
	Source Source    `json:"source"`
	Tunnel string    `json:"tunnel"`
	State  string    `json:"state"`
	Since  time.Time `json:"since"`
	Error  string    `json:"error"`
}

// Check answers POST /v1/tunnels/{id}/check: what Cloudflare's trace saw of one request through the tunnel.
type Check struct {
	OK      bool   `json:"ok"`
	ExitIP  string `json:"exit_ip"`
	Country string `json:"country"`
	Colo    string `json:"colo"`
	Error   string `json:"error"`
}
