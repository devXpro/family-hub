package tunnel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The tunnel directory, data/deployer/tunnel in the stack, which the deployer shares with the daemon (mounted at
// DaemonDir): the deployer writes the keys, the config and the check requests; the daemon writes the status and the
// check results. Every file is 0600 and replaced by a rename, so a reader never sees half of one.
const (
	ConfigFile = "config.json"
	StatusFile = "status.json"
	// StatusPrevFile is the status of the daemon process before: the deployer moves it aside before it starts one,
	// so that only a status of the process that runs counts, and the new process takes its timers from it.
	StatusPrevFile = "status.prev.json"
	KeysDir        = "keys"   // <id>.json: a tunnel's private key and preshared key
	ChecksDir      = "checks" // <nonce>.json: a request; <nonce>.result.json: its answer
	// DaemonDir is where the daemon's container mounts the tunnel directory.
	DaemonDir = "/var/lib/fh-tunnel"
)

// FileVersion is the version of the config and status files.
const FileVersion = 1

// Config is what the deployer asks the daemon to keep in place. It holds no secret: the keys are in KeysDir.
type Config struct {
	Version    int    `json:"version"`
	Seq        uint64 `json:"seq"` // grows with every write: the daemon's status names the seq it reflects
	Generation int64  `json:"generation"`
	// Pool is the module pool (FD_SUBNET_POOL): the exclusions apply to sources in it.
	Pool    netip.Prefix  `json:"pool"`
	Tunnels []LinkConfig  `json:"tunnels"`
	Routes  []RouteConfig `json:"routes"`
	// Exclude are destinations that stay on the main table for every routed source: the pool, the stack's other
	// networks, private resolvers. The daemon adds the main table's own private routes.
	Exclude []netip.Prefix `json:"exclude"`
	// ExcludeFrom are sources inside routed prefixes that stay on the main table: the hub's addresses on module
	// networks.
	ExcludeFrom []netip.Addr `json:"exclude_from"`
	CheckURL    string       `json:"check_url"`
	EveryMS     int64        `json:"every_ms"` // the status round; DefaultEvery when 0
	GraceMS     int64        `json:"grace_ms"` // the grace without a handshake; DefaultGrace when 0
}

// Every is the status round.
func (c Config) Every() time.Duration { return durationOr(c.EveryMS, DefaultEvery) }

// Grace is the time a tunnel without a handshake since it was configured counts as applying.
func (c Config) Grace() time.Duration { return durationOr(c.GraceMS, DefaultGrace) }

func durationOr(ms int64, def time.Duration) time.Duration {
	if ms <= 0 {
		return def
	}
	return time.Duration(ms) * time.Millisecond
}

// Empty tells whether the config asks for no tunnel and no route: the daemon removes everything of its own.
func (c Config) Empty() bool { return len(c.Tunnels) == 0 && len(c.Routes) == 0 }

// LinkConfig is one tunnel as the daemon builds it: Iface(N) with the address, in Table(N).
type LinkConfig struct {
	ID        string       `json:"id"`
	N         int          `json:"n"`
	Address   netip.Prefix `json:"address"`
	MTU       int          `json:"mtu"`
	PublicKey string       `json:"public_key"` // the peer's
	// Endpoint is the peer's address as the deployer resolved it, ip:port; "" while it cannot.
	Endpoint  string `json:"endpoint"`
	Keepalive int    `json:"keepalive"`
	// Error is set when the deployer cannot configure the tunnel: the daemon builds no interface for it and reports
	// the error, and its routes stay pinned (kill switch on) or go direct.
	Error string `json:"error,omitempty"`
	// Code is what Error is (deployapi's TunnelCode*), reported back with it.
	Code string `json:"code,omitempty"`
}

// RouteConfig is one route as the daemon applies it.
type RouteConfig struct {
	Source     netip.Prefix `json:"source"` // a module's /24 or a worker's /32
	Kind       string       `json:"kind"`   // KindModule or KindWorker: the priority band
	Tunnel     string       `json:"tunnel"`
	KillSwitch bool         `json:"kill_switch"`
	LAN        bool         `json:"lan"`
	// Owner is whose source it is: the worker's id or the module's. Another owner of the same source is another
	// route, whose connections the daemon starts afresh.
	Owner string `json:"owner,omitempty"`
}

// Keys are a tunnel's secrets, KeysDir/<id>.json.
type Keys struct {
	PrivateKey   string `json:"private_key"`
	PresharedKey string `json:"preshared_key,omitempty"`
}

// DaemonStatus is what the daemon writes after every round.
type DaemonStatus struct {
	Version int `json:"version"`
	// Instance is the token the deployer gave the daemon's container: a status of another instance (an older
	// container, a boot before) says nothing about the host now.
	Instance   string    `json:"instance"`
	Seq        uint64    `json:"seq"` // the config it reflects
	Generation int64     `json:"generation"`
	At         time.Time `json:"at"`
	Available  bool      `json:"available"`
	Reason     string    `json:"reason,omitempty"`
	// Error is a failure that is no single tunnel's or route's (the netfilter chains, the rules). One that matters to
	// a route is that route's error too, and one that leaves a rule behind is in Leftover.
	Error string `json:"error,omitempty"`
	// Leftover are the sources a rule of the daemon's still sends somewhere though the config routes them no more (a
	// rule it could not delete); RulesUnread says that the rules could not be read, so nothing is known of them.
	Leftover    []netip.Prefix `json:"leftover,omitempty"`
	RulesUnread bool           `json:"rules_unread,omitempty"`
	// Clean says that an empty config was applied and nothing of the tunnels is left on the host.
	Clean   bool          `json:"clean,omitempty"`
	Tunnels []LinkReport  `json:"tunnels"`
	Routes  []RouteReport `json:"routes"`
}

// LinkReport is one tunnel as the daemon found it.
type LinkReport struct {
	ID              string     `json:"id"`
	Iface           string     `json:"iface"`
	State           string     `json:"state"`
	AppliedAt       time.Time  `json:"applied_at"` // when it was (re)built: its grace starts there
	LatestHandshake *time.Time `json:"latest_handshake,omitempty"`
	DownSince       *time.Time `json:"down_since,omitempty"`
	RxBytes         int64      `json:"rx_bytes"`
	TxBytes         int64      `json:"tx_bytes"`
	// SetEndpoint is the endpoint the daemon last gave the kernel; the kernel's own may differ after roaming.
	SetEndpoint string `json:"set_endpoint,omitempty"`
	Error       string `json:"error,omitempty"`
	Code        string `json:"code,omitempty"` // what Error is (deployapi's TunnelCode*)
}

// RouteReport is one route as the daemon applied it.
type RouteReport struct {
	Source netip.Prefix `json:"source"`
	Tunnel string       `json:"tunnel"`
	Owner  string       `json:"owner,omitempty"` // as configured: a daemon process after this one takes it up
	// Via is the table its rule names: ViaTunnel or ViaDirect; "" while it has none.
	Via string `json:"via,omitempty"`
	// Pinned: the kill switch's rules are in place: the rule names the tunnel's table and the netfilter backstop drops
	// what would leave by another way.
	Pinned bool      `json:"pinned,omitempty"`
	Since  time.Time `json:"since"` // when Via last changed
	Error  string    `json:"error,omitempty"`
}

// CheckRequest asks the daemon for one exit check.
type CheckRequest struct {
	Tunnel string `json:"tunnel"`
}

var reNonce = regexp.MustCompile(`^[a-z0-9]{16,32}$`)

// ValidNonce tells whether a check file's name part is one the deployer makes.
func ValidNonce(s string) bool { return reNonce.MatchString(s) }

// WriteJSON writes v to path atomically at 0600, making the directory (0700) when it is missing.
func WriteJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(raw, '\n'))
}

// WriteAtomic replaces path with data at 0600 so that a reader never sees half of it.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// maxFile caps what ReadJSON reads: the files are small, and a planted huge one must not exhaust memory.
const maxFile = 4 << 20

// ReadJSON reads path into v strictly (unknown fields are errors). A missing file is fs.ErrNotExist.
func ReadJSON(path string, v any) error {
	f, err := os.Open(path) //nolint:gosec // G304: a file of the tunnel directory, named by this package
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFile {
		return fmt.Errorf("%s is not a regular file of at most %d bytes", filepath.Base(path), maxFile)
	}
	raw := make([]byte, fi.Size())
	if _, err := io.ReadFull(f, raw); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

// IsNotExist tells whether err says a file is missing.
func IsNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
