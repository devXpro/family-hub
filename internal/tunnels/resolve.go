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
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// MaxTunnels and MaxRoutes are the most tunnels (the hub's counts) and routes the deployer takes in a state.
const (
	MaxTunnels = deployapi.MaxTunnels
	MaxRoutes  = deployapi.MaxRoutes
)

// Why a tunnel with a profile is left out of the desired state (Service.broken, the answers' profile_error). The others
// go on as they are: one tunnel never holds back another's.
const (
	BrokenUnreadable = "unreadable" // its sealed profile does not open with this hub's settings key
	BrokenInvalid    = "invalid"    // its stored profile fails Profile.Check
	BrokenRefused    = "refused"    // the deployer refused it (e.g. its address is one of the server's own)
	BrokenTooMany    = "too_many"   // past MaxTunnels
)

// refusedFor is how long a tunnel the deployer refused stays out before it is offered again, unless it changes.
const refusedFor = 30 * time.Minute

// refusal is a tunnel the deployer refused: the content it refused, and when.
type refusal struct {
	hash string
	at   time.Time
}

// brokenMark is a tunnel a compile left out: why (Broken*), and the content hash of the profile it judged ("" for one
// that does not open), so its word about one profile is never taken for the next.
type brokenMark struct {
	why, hash string
}

// profileHash is the content hash of rec's profile as the state carries it, "" without one.
func profileHash(rec Record) string {
	if rec.Profile == nil {
		return ""
	}
	return specHash(spec(WireID(rec.Key), *rec.Profile))
}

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

// desired compiles the desired state from the tunnels and the registry, without its generation, tunnel by tunnel:
// every tunnel with a profile, and a route for every module the hub's tunnel has on. A family's tunnel routes no module
// (only the workers of the modules it has on, through Extra), but it is brought up all the same.
//
// A tunnel that cannot go (unreadable, invalid, refused by the deployer, past MaxTunnels) is left out and named in
// broken by key; the others go as they are. Past MaxRoutes the newest workers' routes are left out (the extra
// routes come oldest first), so the deployer never refuses the state as a whole and those workers do not start. Its routes stay: the deployer holds a kill-switch route to a tunnel the
// state does not have (its module does not run), and lets one without a kill switch go direct, as a tunnel that is
// down would. An error is the store's or the registry's.
func (s *Service) desired(ctx context.Context) (deployclient.TunnelState, map[string]brokenMark, error) {
	st := deployclient.TunnelState{Tunnels: []deployclient.TunnelSpec{}, Routes: []deployclient.TunnelRoute{}}
	broken := map[string]brokenMark{}
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return st, nil, err
	}
	mans, err := s.manifests(ctx)
	if err != nil {
		return st, nil, err
	}
	// The hub's tunnel first, so past MaxTunnels it is a family's that waits.
	slices.SortStableFunc(recs, func(a, b Record) int {
		return cmp.Compare(hubFirst(a), hubFirst(b))
	})
	known := map[string]bool{}
	left := 0 // the routes past MaxRoutes: the newest workers', which then do not start
	add := func(r deployclient.TunnelRoute) {
		if len(st.Routes) >= MaxRoutes {
			left++
			return
		}
		st.Routes = append(st.Routes, r)
	}
	for _, rec := range recs {
		if !rec.hasProfile() {
			continue
		}
		id := WireID(rec.Key)
		known[id] = true
		if why := s.brokenNow(rec, len(st.Tunnels)); why != "" {
			broken[rec.Key] = brokenMark{why: why, hash: profileHash(rec)}
		} else {
			st.Tunnels = append(st.Tunnels, spec(id, *rec.Profile))
		}
		if rec.Key != HubKey {
			continue
		}
		for _, m := range slices.Sorted(maps.Keys(rec.Modules)) {
			row := rec.Modules[m]
			if !row.On {
				continue
			}
			add(deployclient.TunnelRoute{Source: deployclient.RouteSource{Module: string(m)}, Tunnel: id,
				KillSwitch: KillSwitch(row, mans[m], rec.KillSwitch).On, LAN: LAN(row, rec.LAN).On})
		}
	}
	if s.Extra != nil {
		more, err := s.Extra.TunnelRoutes(ctx)
		if err != nil {
			return st, nil, fmt.Errorf("tunnels: the extra routes: %w", err)
		}
		for _, r := range more {
			if known[r.Tunnel] {
				add(r)
			}
		}
	}
	if (left > 0) != s.overRoutes {
		s.overRoutes = left > 0
		if left > 0 {
			s.log.Error("tunnels: the desired state holds as many routes as the deployer takes; the newest "+
				"workers' are left out, and they do not start", zap.Int("left_out", left))
		} else {
			s.log.Info("tunnels: the desired state holds every route again")
		}
	}
	slices.SortFunc(st.Tunnels, func(a, b deployclient.TunnelSpec) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortStableFunc(st.Routes, func(a, b deployclient.TunnelRoute) int {
		return cmp.Or(cmp.Compare(a.Tunnel, b.Tunnel), cmp.Compare(a.Source.Module, b.Source.Module),
			cmp.Compare(a.Source.Worker, b.Source.Worker))
	})
	return st, broken, nil
}

// brokenNow is why rec cannot go into a state that has n tunnels already, or "". syncMu is held (s.refused).
func (s *Service) brokenNow(rec Record, n int) string {
	switch {
	case rec.Unreadable:
		return BrokenUnreadable
	case rec.Profile.Check() != nil:
		return BrokenInvalid
	case n >= MaxTunnels:
		return BrokenTooMany
	}
	id := WireID(rec.Key)
	if r, ok := s.refused[id]; ok {
		if r.hash == specHash(spec(id, *rec.Profile)) && s.now().Sub(r.at) < refusedFor {
			return BrokenRefused
		}
		delete(s.refused, id) // changed, or time to offer it again
	}
	return ""
}

// specHash is the content hash of one tunnel of the state.
func specHash(t deployclient.TunnelSpec) string {
	b, _ := json.Marshal(t) //nolint:errchkjson // plain strings and ints: it cannot fail
	sum := sha256.Sum256(b)
	return string(sum[:])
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

// hubFirst orders the hub's tunnel before the families'.
func hubFirst(r Record) int {
	if r.Key == HubKey {
		return 0
	}
	return 1
}
