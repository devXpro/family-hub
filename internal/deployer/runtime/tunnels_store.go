package runtime

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// tunnelRecord is the runtime's record of the hub's tunnels in runtime.json: the desired state as the hub sent it,
// without its keys (those are 0600 files in data/deployer/tunnel/keys), and what the host was given of it.
type tunnelRecord struct {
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

// check refuses a damaged record: a nil one is fine.
func (r *tunnelRecord) check() error {
	if r == nil {
		return nil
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

// tunnels is a copy of the record; nil when the hub never sent a state.
func (s *store) tunnels() (*tunnelRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	return cloneRecord(s.data.Tunnels)
}

// setTunnels replaces the record.
func (s *store) setTunnels(r *tunnelRecord) error {
	if err := r.check(); err != nil {
		return err
	}
	c, err := cloneRecord(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	old := s.data.Tunnels
	s.data.Tunnels = c
	if err := s.save(); err != nil {
		s.data.Tunnels = old
		return err
	}
	return nil
}

// cloneRecord copies a record through its JSON, as it is kept.
func cloneRecord(r *tunnelRecord) (*tunnelRecord, error) {
	if r == nil {
		return nil, nil
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var c tunnelRecord
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &c, nil
}
