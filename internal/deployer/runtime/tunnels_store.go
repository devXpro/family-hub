package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// TunnelsFile is the runtime's record of the hub's tunnels in data/deployer, next to runtime.json but apart from it:
// a deployer that knows nothing of tunnels never reads it, and one that does keeps its generation after the last
// tunnel went (the tunnel directory goes then).
const TunnelsFile = "tunnels.json"

const tunnelsVersion = 1

// tunnelRecord is tunnels.json: the desired state as the hub sent it, without its keys (those are 0600 files in
// data/deployer/tunnel/keys), and what the host was given of it.
type tunnelRecord struct {
	Version int `json:"version"`
	// Generation is the last state accepted; Applied the last one the tunnel daemon applied.
	Generation int64 `json:"generation"`
	Applied    int64 `json:"applied"`
	// Digest is the sha256 of the whole state as sent, keys included: a state sent again under its generation is
	// the same one only when it matches. It reveals nothing of the keys (random 256-bit values).
	Digest string `json:"digest"`
	// State is the state with its keys blanked.
	State tunnel.State `json:"state"`
	// N is each tunnel's number: its interface fhwg-<n> and its routing table.
	N map[string]int `json:"n"`
	// Active says that a tunnel daemon was started for this stack and has not yet reported the host clean: while it
	// is set, the firewall keeps its jump to FAMILY-HUB-TUN and the daemon runs, even for a state without tunnels.
	Active bool `json:"active,omitempty"`
}

// check refuses a damaged record.
func (r *tunnelRecord) check() error {
	if r.Version != tunnelsVersion {
		return fmt.Errorf("version %d, this deployer reads %d", r.Version, tunnelsVersion)
	}
	if r.Generation < 0 || r.Applied < 0 {
		return errors.New("a tunnel generation is negative")
	}
	seen := map[int]bool{}
	for _, t := range r.State.Tunnels {
		n, ok := r.N[t.ID]
		if !ok || n < 1 || n > tunnel.MaxTunnels || seen[n] {
			return fmt.Errorf("the tunnel %q has no number of its own", t.ID)
		}
		seen[n] = true
	}
	return nil
}

// tunnelsPath is tunnels.json as this process sees it.
func (h *Host) tunnelsPath() string { return h.local(rel("data/deployer", TunnelsFile)) }

// readTunnels reads tunnels.json strictly: nil when it does not exist (the hub never sent a state), an error when it
// is damaged. Writers replace it by a rename, so a reader never sees half of it and needs no lock.
func readTunnels(path string) (*tunnelRecord, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the runtime's own file in data/deployer
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", TunnelsFile, err)
	}
	var r tunnelRecord
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", TunnelsFile, err)
	}
	if err := r.check(); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", TunnelsFile, err)
	}
	return &r, nil
}

// tunnelFile is tunnels.json for its writers: every change reads the record, changes it and writes it in one go,
// under one lock, so a PUT and a round never write over each other's change.
type tunnelFile struct {
	path string
	mu   sync.Mutex
}

func (f *tunnelFile) get() (*tunnelRecord, error) { return readTunnels(f.path) }

// update hands fn the record (nil when there is none, damaged when err is set) and writes what fn returns; fn
// returning nil writes nothing. It returns fn's error, else the write's.
func (f *tunnelFile) update(fn func(cur *tunnelRecord, err error) (*tunnelRecord, error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	next, err := fn(readTunnels(f.path))
	if err != nil || next == nil {
		return err
	}
	next.Version = tunnelsVersion
	if err := next.check(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	return writeAtomic(f.path, append(raw, '\n'), 0o600)
}
