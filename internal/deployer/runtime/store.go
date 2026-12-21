package runtime

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// StoreFile is the runtime's own record in data/deployer: the stack's id and the subnet of every module network.
// It sits next to state.json, which belongs to the jobs runner, and moves with the stack folder.
const StoreFile = "runtime.json"

const storeVersion = 1

var reStack = regexp.MustCompile(`^[a-z2-7]{12}$`)

type storeData struct {
	Version int               `json:"version"`
	Stack   string            `json:"stack"`   // labels everything this stack's runtime creates
	Subnets map[string]string `json:"subnets"` // network name -> its /24
	// Tunnels is the hub's desired tunnel state without its keys (tunnels.go); absent while the hub never sent one.
	Tunnels *tunnelRecord `json:"tunnels,omitempty"`
}

// store is runtime.json. It is read once and written atomically on every change.
type store struct {
	path string

	mu     sync.Mutex
	data   storeData
	loaded bool
}

func newStore(path string) *store { return &store{path: path} }

// load reads the file once. A missing file is an empty record; a damaged one is an error, so the runtime never
// forgets which containers are its own.
func (s *store) load() error {
	if s.loaded {
		return nil
	}
	raw, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.data = storeData{Version: storeVersion, Subnets: map[string]string{}}
		s.loaded = true
		return nil
	case err != nil:
		return fmt.Errorf("runtime: %w", err)
	}
	var d storeData
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return fmt.Errorf("runtime: %s: %w", s.path, err)
	}
	if d.Version != storeVersion || (d.Stack != "" && !reStack.MatchString(d.Stack)) {
		return fmt.Errorf("runtime: %s is damaged", s.path)
	}
	if d.Subnets == nil {
		d.Subnets = map[string]string{}
	}
	for name, cidr := range d.Subnets {
		if p, err := netip.ParsePrefix(cidr); err != nil || !p.Addr().Is4() || !strings.HasPrefix(name, "fh-") {
			return fmt.Errorf("runtime: %s is damaged at %q", s.path, name)
		}
	}
	if err := d.Tunnels.check(); err != nil {
		return fmt.Errorf("runtime: %s is damaged: %w", s.path, err)
	}
	s.data, s.loaded = d, true
	return nil
}

// Stack returns the stack's id, making one when create is set and the record has none. Without one nothing of
// this stack exists yet, and the id is "".
func (s *store) Stack(create bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return "", err
	}
	if s.data.Stack == "" && create {
		s.data.Stack = strings.ToLower(rand.Text())[:12]
		if err := s.save(); err != nil {
			s.data.Stack = ""
			return "", err
		}
	}
	return s.data.Stack, nil
}

// Subnets returns the recorded subnets by network name.
func (s *store) Subnets() (map[string]netip.Prefix, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	out := make(map[string]netip.Prefix, len(s.data.Subnets))
	for name, cidr := range s.data.Subnets {
		out[name] = netip.MustParsePrefix(cidr) // checked by load
	}
	return out, nil
}

// SetSubnet records the subnet of a network, or forgets it when p is invalid.
func (s *store) SetSubnet(name string, p netip.Prefix) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	old := maps.Clone(s.data.Subnets)
	if p.IsValid() {
		if s.data.Subnets[name] == p.String() {
			return nil
		}
		s.data.Subnets[name] = p.String()
	} else {
		if _, ok := s.data.Subnets[name]; !ok {
			return nil
		}
		delete(s.data.Subnets, name)
	}
	if err := s.save(); err != nil {
		s.data.Subnets = old
		return err
	}
	return nil
}

func (s *store) save() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.path, append(raw, '\n'), 0o600)
}

// writeAtomic replaces path with data so a reader never sees half of it. The file gets mode before it appears.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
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
