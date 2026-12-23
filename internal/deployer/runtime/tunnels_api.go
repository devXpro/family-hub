package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// PutTunnels keeps a desired state (PUT /v1/tunnels): the keys in 0600 files, the rest in data/deployer/tunnels.json.
// It is applied in the background; the status shows how far. An invalid state is tunnel.ErrInvalid; one older than the
// state kept, or another state under the same generation, core.ErrConflict. A tunnel whose address or peer this host
// may not take is no reason to refuse the state: that tunnel alone is in error (compile).
func (r *Runtime) PutTunnels(_ context.Context, s tunnel.State) (tunnel.Ack, error) {
	return r.tun.put(s)
}

// Tunnels is the tunnels' status (GET /v1/tunnels).
func (r *Runtime) Tunnels(context.Context) tunnel.Status { return r.tun.statusOf() }

// CheckTunnel runs the exit check of one tunnel (POST /v1/tunnels/{id}/check): an unknown tunnel is
// core.ErrNotFound.
func (r *Runtime) CheckTunnel(ctx context.Context, id string) (tunnel.Check, error) {
	return r.tun.check(ctx, id)
}

func (t *tunnels) put(s tunnel.State) (tunnel.Ack, error) {
	if err := s.Validate(); err != nil {
		return tunnel.Ack{}, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return tunnel.Ack{}, err
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])

	same, hadTunnels := false, false
	err = t.file.update(func(cur *tunnelRecord, err error) (*tunnelRecord, error) {
		next := &tunnelRecord{Generation: s.Generation, Digest: digest, N: map[string]int{}}
		hadTunnels = err == nil && cur != nil && len(cur.State.Tunnels) > 0
		switch {
		case err != nil:
			// A damaged record is replaced by the hub's whole state; the host may hold tunnels of it.
			t.log.Warn("the tunnels' record cannot be read: the new state replaces it", zap.Error(err))
			next.Active, cur = true, nil
		case cur == nil:
		case s.Generation < cur.Generation:
			return nil, fmt.Errorf("%w: generation %d is older than the deployer's %d", core.ErrConflict,
				s.Generation, cur.Generation)
		case s.Generation == cur.Generation && digest == cur.Digest:
			same = true
			return nil, nil // the same state again
		case s.Generation == cur.Generation:
			return nil, fmt.Errorf("%w: generation %d is a different state already", core.ErrConflict, s.Generation)
		default:
			next.Applied, next.Active = cur.Applied, cur.Active
		}
		// The numbers: a tunnel keeps its own, a new one takes the lowest free.
		used := map[int]bool{}
		for _, tun := range s.Tunnels {
			if cur != nil {
				if n, ok := cur.N[tun.ID]; ok {
					next.N[tun.ID], used[n] = n, true
				}
			}
		}
		for _, tun := range s.Tunnels {
			if _, ok := next.N[tun.ID]; ok {
				continue
			}
			for n := 1; n <= tunnel.MaxTunnels; n++ {
				if !used[n] {
					next.N[tun.ID], used[n] = n, true
					break
				}
			}
		}
		// The keys first: the record is what commits the state.
		if err := t.writeKeys(s); err != nil {
			return nil, fmt.Errorf("keep the tunnels' keys: %w", err)
		}
		next.State = blanked(s)
		return next, nil
	})
	if err != nil {
		return tunnel.Ack{}, err
	}
	if !same {
		t.mu.Lock()
		t.noteChanges(s, hadTunnels)
		t.mu.Unlock()
		t.log.Info("a new tunnel state", zap.Int64("generation", s.Generation), zap.Int("tunnels", len(s.Tunnels)),
			zap.Int("routes", len(s.Routes)))
		t.poke()
	}
	return tunnel.Ack{Generation: s.Generation}, nil
}

// blanked is the state without its keys, as tunnels.json keeps it.
func blanked(s tunnel.State) tunnel.State {
	out := s
	out.Tunnels = make([]tunnel.Tunnel, len(s.Tunnels))
	for i, tun := range s.Tunnels {
		w := *tun.WireGuard
		w.PrivateKey, w.Peer.PresharedKey = "", ""
		tun.WireGuard = &w
		out.Tunnels[i] = tun
	}
	out.Routes = slices.Clone(s.Routes)
	return out
}

// writeKeys writes each tunnel's keys to its 0600 file, only when they changed, and removes the files of tunnels
// that are gone. Nothing here ever logs a key.
func (t *tunnels) writeKeys(s tunnel.State) error {
	dir := t.keysDir()
	keep := map[string]bool{}
	for _, tun := range s.Tunnels {
		name := tun.ID + ".json"
		keep[name] = true
		k := tunnel.Keys{PrivateKey: tun.WireGuard.PrivateKey, PresharedKey: tun.WireGuard.Peer.PresharedKey}
		var old tunnel.Keys
		if err := tunnel.ReadJSON(filepath.Join(dir, name), &old); err == nil && old == k {
			continue
		}
		if err := tunnel.WriteJSON(filepath.Join(dir, name), k); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// statusOf is the status: the record as the daemon that runs last reported it.
func (t *tunnels) statusOf() tunnel.Status {
	st := tunnel.Status{Tunnels: []tunnel.LinkStatus{}, Routes: []tunnel.RouteStatus{},
		AppliedGeneration: new(int64)} // always said, also before the first state
	st.Available, st.Reason = t.available()
	rec, err := t.record()
	if err != nil {
		st.Available, st.Reason = false, "the deployer's record of the tunnels cannot be read ("+err.Error()+
			"): no module starts until it can, and a new state replaces it"
		return st
	}
	if rec == nil {
		return st
	}
	st.Generation, *st.AppliedGeneration = rec.Generation, rec.Applied
	ds := t.current()
	now := t.r.now().UTC()
	stale := ""
	silent := t.o.Every > 0 && t.silence() > 4*t.o.Every
	switch {
	case ds != nil && silent:
		stale = "the tunnel daemon has not reported since " + ds.At.Format(time.RFC3339)
	case ds == nil && active(rec) && st.Available && (silent || t.o.Every <= 0):
		// The daemon's first report, after a start of the deployer's or of the tunnels', is awaited as long as a
		// silence may last: meanwhile a tunnel is applying, without an error a family would read after every deploy.
		stale = "the tunnel daemon is not running yet"
	}
	states := map[string]string{}
	for _, tun := range rec.State.Tunnels {
		ts := tunnel.LinkStatus{ID: tun.ID, Interface: tunnel.Iface(rec.N[tun.ID]), State: tunnel.StateApplying}
		switch {
		case !st.Available:
			ts.State, ts.Error = tunnel.StateError, st.Reason
		case ds != nil && t.reflects(ds, tun.ID): // a report of the tunnel as it is now: else it is applying
			for _, rep := range ds.Tunnels {
				if rep.ID == tun.ID {
					ts.State = rep.State
					ts.LatestHandshake, ts.DownSince = deployapi.NullTimeOf(rep.LatestHandshake), deployapi.NullTimeOf(rep.DownSince)
					ts.RxBytes, ts.TxBytes, ts.Error, ts.Code = rep.RxBytes, rep.TxBytes, rep.Error, rep.Code
				}
			}
		}
		t.mu.Lock()
		if res := t.resolved[tun.ID]; res != nil && res.err != "" {
			code := deployapi.TunnelCodeEndpointUnresolved
			if res.refused {
				code = deployapi.TunnelCodeEndpointRefused
			}
			if !strings.Contains(ts.Error, res.err) {
				ts.Error = joinText(ts.Error, res.err) // a refusal may be the daemon's report already
			}
			ts.Code = strongerCode(ts.Code, code)
		}
		t.mu.Unlock()
		ts.Error = joinText(ts.Error, stale)
		switch {
		case ts.Error == "":
			ts.Code = ""
		case ts.Code == "":
			ts.Code = deployapi.TunnelCodeError // the host, a stale daemon, or a daemon that says no code
		}
		states[tun.ID] = ts.State
		st.Tunnels = append(st.Tunnels, ts)
	}
	for i, r := range rec.State.Routes {
		rs := tunnel.RouteStatus{Source: r.Source, Tunnel: r.Tunnel}
		key := r.Source.Key() + ">" + r.Tunnel
		switch p := rec.State.RouteProblem(i); {
		case p != "" && r.KillSwitch && rec.State.MissingTunnel(i):
			rs.State, rs.Error, rs.Code, key = tunnel.RouteError, p+": its kill switch holds it with no way out until "+
				"the route goes", deployapi.RouteCodeRefused, "#"+strconv.Itoa(i)
		case p != "":
			rs.State, rs.Error, rs.Code, key = tunnel.RouteError, p, deployapi.RouteCodeRefused, "#"+strconv.Itoa(i)
		case !st.Available:
			rs.State, rs.Error, rs.Code = tunnel.RouteError, st.Reason, deployapi.RouteCodeError
		case !t.runs(r.Source):
			rs.State = tunnel.RoutePending
		default:
			rep, state, _, ok := t.report(rec, i) // the last report, also of a config before the route's change
			switch {
			case !ok:
				rs.State = tunnel.RoutePending
			case rep.Error != "":
				rs.State, rs.Error, rs.Code = tunnel.RouteError, rep.Error, deployapi.RouteCodeError
			default:
				rs.State = tunnel.RouteState(rep.Via, cmpOr(state, states[r.Tunnel]))
			}
		}
		rs.Since = deployapi.NullTime{Time: t.mark(key, rs.State, now)}
		st.Routes = append(st.Routes, rs)
	}
	return st
}

// codeRank orders the codes of a tunnel's error: of several, the status says the one a person can act on first, as a
// hub that sorts the words does (an address before a peer, a peer refused before one that does not resolve).
var codeRank = map[string]int{deployapi.TunnelCodeError: 1, deployapi.TunnelCodeEndpointUnresolved: 2,
	deployapi.TunnelCodeEndpointRefused: 3, deployapi.TunnelCodeAddressRefused: 4}

// strongerCode is the one of a and b that codeRank puts first.
func strongerCode(a, b string) string {
	if codeRank[b] > codeRank[a] {
		return b
	}
	return a
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// runs tells whether a route's source runs: a module the runtime keeps running, a worker the workers know.
func (t *tunnels) runs(s tunnel.Source) bool {
	switch s.Kind() {
	case tunnel.KindModule:
		t.r.wantMu.Lock()
		_, ok := t.r.want[s.Module]
		t.r.wantMu.Unlock()
		return ok
	case tunnel.KindWorker:
		t.mu.Lock()
		l := t.workers
		t.mu.Unlock()
		if l == nil {
			return false
		}
		_, ok := l.WorkerIP(s.Worker)
		return ok
	}
	return false
}

// mark returns since when a route has had state, now when it just changed.
func (t *tunnels) mark(key, state string, now time.Time) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.marks[key]
	if !ok || m.state != state {
		m = routeMark{state: state, since: now}
		t.marks[key] = m
	}
	return m.since
}

func joinText(a, b string) string {
	switch {
	case b == "":
		return a
	case a == "":
		return b
	}
	return a + "; " + b
}

// check runs one exit check through the daemon: a request file in, its result out.
func (t *tunnels) check(ctx context.Context, id string) (tunnel.Check, error) {
	rec, err := t.record()
	if err != nil {
		return tunnel.Check{}, err
	}
	found := false
	if rec != nil {
		for _, tun := range rec.State.Tunnels {
			found = found || tun.ID == id
		}
	}
	if !found {
		return tunnel.Check{}, fmt.Errorf("tunnel %q: %w", cutText(id), core.ErrNotFound)
	}
	if ok, why := t.available(); !ok {
		return tunnel.Check{Error: why}, nil
	}
	if t.current() == nil {
		return tunnel.Check{Error: "the tunnel daemon is not running yet"}, nil
	}
	t.mu.Lock()
	if t.checking[id] {
		t.mu.Unlock()
		return tunnel.Check{Error: "a check of this tunnel runs already"}, nil
	}
	t.checking[id] = true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.checking, id)
		t.mu.Unlock()
	}()
	dir := filepath.Join(t.dir(), tunnel.ChecksDir)
	nonce := strings.ToLower(rand.Text())[:16]
	req, res := filepath.Join(dir, nonce+".json"), filepath.Join(dir, nonce+".result.json")
	defer func() {
		_ = os.Remove(req)
		_ = os.Remove(res)
	}()
	if err := tunnel.WriteJSON(req, tunnel.CheckRequest{Tunnel: id}); err != nil {
		return tunnel.Check{}, err
	}
	deadline := time.Now().Add(tunnel.CheckTimeout + 5*time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return tunnel.Check{}, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		var c tunnel.Check
		raw, err := os.ReadFile(res) //nolint:gosec // G304: the daemon's answer in the tunnel directory, named here
		if err != nil {
			continue
		}
		if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&c); err != nil {
			return tunnel.Check{Error: "the tunnel daemon's answer cannot be read"}, nil
		}
		return c, nil
	}
	return tunnel.Check{Error: "the tunnel daemon did not answer the check"}, nil
}
