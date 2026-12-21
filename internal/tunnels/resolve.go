package tunnels

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// MaxTunnels is the most tunnels the deployer takes; the hub's tunnel counts.
const MaxTunnels = 64

var (
	// ErrUnreadable is a stored profile that does not open with this hub's settings key. The hub then sends the
	// deployer no new state (the host keeps the one it has) until the profile is uploaded again or removed.
	ErrUnreadable = errors.New("tunnels: a stored profile does not open; upload it again")
	// ErrTooManyTunnels is more profiles than the deployer takes.
	ErrTooManyTunnels = errors.New("tunnels: more tunnels than the deployer takes")
)

// Sources of a resolved switch: where the effective value of a module's switch comes from.
const (
	SourceOverride = "override" // the tunnel's own setting for the module
	SourceModule   = "module"   // the module's manifest (tunnel.kill_switch)
	SourceTunnel   = "tunnel"   // the tunnel's general switch
)

// Value is a resolved switch and where it came from.
type Value struct {
	On     bool
	Source string
}

// KillSwitch resolves the kill switch of a module's route through a tunnel: the tunnel's override for the module,
// else the module's manifest default, else the tunnel's general switch. man is nil when the hub does not know the
// module now (it is not deployed); its route then takes the override or the general switch.
func KillSwitch(row ModuleRow, man *contract.Manifest, general bool) Value {
	if row.KillSwitch != nil {
		return Value{On: *row.KillSwitch, Source: SourceOverride}
	}
	if man != nil && man.Tunnel != nil && man.Tunnel.KillSwitch != nil {
		return Value{On: *man.Tunnel.KillSwitch, Source: SourceModule}
	}
	return Value{On: general, Source: SourceTunnel}
}

// LAN resolves whether a module's route may reach the home network behind the tunnel: the tunnel's override for the
// module, else its general switch.
func LAN(row ModuleRow, general bool) Value {
	if row.LAN != nil {
		return Value{On: *row.LAN, Source: SourceOverride}
	}
	return Value{On: general, Source: SourceTunnel}
}

// EligibleForFamily reports whether a family may put a module through its own tunnel: only a module whose traffic
// serves one family at a time, which is its workers (a shared process serves every family and cannot be split), so
// the modules that declare workers. A family's tunnel routes those workers, never the module's shared processes.
func EligibleForFamily(man contract.Manifest) bool { return len(man.Workers) > 0 }

// WorkerRoute is where one worker's traffic goes: a tunnel's WireID, or "" for the server's own line, with its
// switches.
type WorkerRoute struct {
	Tunnel     string
	KillSwitch bool
	LAN        bool
}

// Direct reports whether the route goes through no tunnel.
func (r WorkerRoute) Direct() bool { return r.Tunnel == "" }

// RouteForWorker resolves the route of a worker of module m for family a: the family's own tunnel when the family put
// m through it (m eligible and on for the family), else the hub's tunnel when the superadmin put m through it, else
// direct. A module the registry does not have is core.ErrNotFound.
func (s *Service) RouteForWorker(ctx context.Context, a core.AccountID, m core.ModuleID) (WorkerRoute, error) {
	_, man, err := s.Registry.Get(ctx, m)
	if err != nil {
		return WorkerRoute{}, err
	}
	fam, err := s.record(ctx, AccountKey(a))
	if err != nil {
		return WorkerRoute{}, err
	}
	if row, ok := fam.Modules[m]; ok && row.On && fam.hasProfile() && EligibleForFamily(man) {
		on, err := s.Registry.Enabled(ctx, a, m)
		if err != nil {
			return WorkerRoute{}, err
		}
		if on {
			return WorkerRoute{Tunnel: WireID(fam.Key), KillSwitch: KillSwitch(row, &man, fam.KillSwitch).On,
				LAN: LAN(row, fam.LAN).On}, nil
		}
	}
	hub, err := s.record(ctx, HubKey)
	if err != nil {
		return WorkerRoute{}, err
	}
	if row, ok := hub.Modules[m]; ok && row.On && hub.hasProfile() {
		return WorkerRoute{Tunnel: HubKey, KillSwitch: KillSwitch(row, &man, hub.KillSwitch).On,
			LAN: LAN(row, hub.LAN).On}, nil
	}
	return WorkerRoute{}, nil
}

// record is the tunnel of key, or an empty one when there is none.
func (s *Service) record(ctx context.Context, key string) (Record, error) {
	rec, err := s.Store.Tunnel(ctx, key)
	if errors.Is(err, core.ErrNotFound) {
		return Record{Key: key}, nil
	}
	return rec, err
}

// manifests returns the manifest of every module the registry has; one that does not parse is left out (unknown).
func (s *Service) manifests(ctx context.Context) (map[core.ModuleID]*contract.Manifest, error) {
	mods, err := s.Registry.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[core.ModuleID]*contract.Manifest, len(mods))
	for _, m := range mods {
		if man, err := modules.ManifestOf(m); err == nil {
			out[m.ID] = &man
		}
	}
	return out, nil
}

// desired compiles the desired state from the tunnels and the registry, without its generation: every tunnel with a
// profile, and a route for every module the hub's tunnel has on. A family's tunnel routes no module (only its workers,
// in phase 2, through Extra), but it is brought up all the same.
func (s *Service) desired(ctx context.Context) (deployclient.TunnelState, error) {
	st := deployclient.TunnelState{Tunnels: []deployclient.TunnelSpec{}, Routes: []deployclient.TunnelRoute{}}
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return st, err
	}
	mans, err := s.manifests(ctx)
	if err != nil {
		return st, err
	}
	ids := map[string]bool{}
	for _, rec := range recs {
		if rec.Unreadable {
			return st, fmt.Errorf("%w (%s)", ErrUnreadable, rec.Key)
		}
		if rec.Profile == nil {
			continue
		}
		id := WireID(rec.Key)
		ids[id] = true
		st.Tunnels = append(st.Tunnels, spec(id, *rec.Profile))
		if rec.Key != HubKey {
			continue
		}
		for _, m := range slices.Sorted(maps.Keys(rec.Modules)) {
			row := rec.Modules[m]
			if !row.On {
				continue
			}
			st.Routes = append(st.Routes, deployclient.TunnelRoute{Source: deployclient.RouteSource{Module: string(m)},
				Tunnel: id, KillSwitch: KillSwitch(row, mans[m], rec.KillSwitch).On, LAN: LAN(row, rec.LAN).On})
		}
	}
	if len(st.Tunnels) > MaxTunnels {
		return st, ErrTooManyTunnels
	}
	if s.Extra != nil {
		more, err := s.Extra.TunnelRoutes(ctx)
		if err != nil {
			return st, fmt.Errorf("tunnels: the extra routes: %w", err)
		}
		for _, r := range more {
			if ids[r.Tunnel] {
				st.Routes = append(st.Routes, r)
			}
		}
	}
	slices.SortFunc(st.Tunnels, func(a, b deployclient.TunnelSpec) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(st.Routes, func(a, b deployclient.TunnelRoute) int {
		return cmp.Or(cmp.Compare(a.Tunnel, b.Tunnel), cmp.Compare(a.Source.Module, b.Source.Module),
			cmp.Compare(a.Source.Worker, b.Source.Worker))
	})
	return st, nil
}

// spec is the deployer's form of profile p as tunnel id.
func spec(id string, p Profile) deployclient.TunnelSpec {
	return deployclient.TunnelSpec{ID: id, Type: deployclient.TunnelTypeWireGuard, WireGuard: &deployclient.WireGuard{
		PrivateKey: p.PrivateKey, Address: p.Address.String(), MTU: p.MTU,
		Peer: deployclient.WireGuardPeer{PublicKey: p.PeerKey, PresharedKey: p.PresharedKey,
			Endpoint: net.JoinHostPort(p.EndpointHost, strconv.Itoa(p.EndpointPort)), Keepalive: p.Keepalive}}}
}

// hashOf is the content hash of a state without its generation: two states with the same hash are the same state.
func hashOf(st deployclient.TunnelState) (string, error) {
	st.Generation = 0
	b, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return string(sum[:]), nil
}
