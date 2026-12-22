package runtime

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// The kill switch fails closed, as the firewall does (fwdown.go). A module whose route has the kill switch on never
// runs with direct egress because its tunnel's rules are not in place:
//   - its start (up) waits up to GateTimeout for the daemon that runs to report the route pinned (its ip rule names
//     the tunnel's table, which holds an unreachable route behind the tunnel's own, and the filter chain's backstop
//     drops what would leave another way), and fails if it is not;
//   - the supervisor restarts none of its crashed containers while the route is not pinned;
//   - while it runs, a route that stays unpinned for GateTimeout (a new kill-switch route the daemon cannot apply,
//     the daemon gone) pauses its main and process containers, and they are unpaused once it is pinned again;
//     the firewall's own resume (fwdown.go) leaves them paused meanwhile.
//
// A route with the kill switch off waits for its rules too, but starts without them after the timeout: direct is
// what its kill switch allows.

// firstRoute is the route of src: the first of the state with its source (a later one is a problem).
func firstRoute(rec *tunnelRecord, src tunnel.Source) (int, tunnel.Route, bool) {
	if rec == nil || src.Key() == "" {
		return 0, tunnel.Route{}, false
	}
	for i, r := range rec.State.Routes {
		if r.Source.Key() == src.Key() {
			return i, r, true
		}
	}
	return 0, tunnel.Route{}, false
}

// report is the daemon's report of route i of rec, as the daemon that runs last applied it, and its tunnel's state:
// false when it has none. current says whether that status reflects the config in which the route last changed
// (seqOf).
func (t *tunnels) report(rec *tunnelRecord, i int) (_ tunnel.RouteReport, _ string, current, _ bool) {
	r := rec.State.Routes[i]
	if rec.State.RouteProblem(i) != "" {
		return tunnel.RouteReport{}, "", false, false
	}
	subnets, err := t.h.store.Subnets()
	if err != nil {
		return tunnel.RouteReport{}, "", false, false
	}
	src, ok := t.source(r.Source, subnets)
	if !ok {
		return tunnel.RouteReport{}, "", false, false
	}
	st := t.current()
	if st == nil {
		return tunnel.RouteReport{}, "", false, false
	}
	t.mu.Lock()
	current = st.Seq >= t.seqOf(src)
	t.mu.Unlock()
	state := ""
	for _, tr := range st.Tunnels {
		if tr.ID == r.Tunnel {
			state = tr.State
		}
	}
	for _, rep := range st.Routes {
		if rep.Source == src && rep.Tunnel == r.Tunnel {
			return rep, state, current, true
		}
	}
	return tunnel.RouteReport{}, "", false, false
}

// inPlace tells whether route i is applied as its kill switch needs: pinned with it on, any rule with it off, as the
// daemon that runs reports it, with no error of its own, for a config in which the route is as it is now. A change of
// another route, another tunnel or the exclusions does not take it out of place (report).
func (t *tunnels) inPlace(rec *tunnelRecord, i int) bool {
	rep, _, current, ok := t.report(rec, i)
	if !ok || !current || rep.Error != "" {
		return false
	}
	if rec.State.Routes[i].KillSwitch {
		return rep.Pinned
	}
	return rep.Via != ""
}

// holds tells whether module id has a kill-switch route that is not pinned: then none of its containers may run. A
// record that cannot be read holds every module.
func (t *tunnels) holds(id string) bool {
	if id == "" {
		return false
	}
	rec, err := t.record()
	if err != nil {
		return true
	}
	i, r, ok := firstRoute(rec, tunnel.ModuleSource(id))
	return ok && r.KillSwitch && !t.inPlace(rec, i)
}

// gate is the start of a source's containers (up): a no-op without a route; else a round, so that the config holds
// the source's address, and a wait for its rules. A record that cannot be read refuses every start: it might hold a
// kill-switch route for the source.
func (t *tunnels) gate(ctx context.Context, src tunnel.Source) error {
	rec, err := t.record()
	if err != nil {
		return fmt.Errorf("%s does not start while the tunnels' record cannot be read (%w)", src.Key(), err)
	}
	i, r, ok := firstRoute(rec, src)
	if !ok {
		return nil
	}
	what := src.Key()
	refuse := func(why string) error {
		if r.KillSwitch {
			return fmt.Errorf("%s does not start: its route's kill switch is on and %s", what, why)
		}
		t.log.Warn("starts without its tunnel: its route's kill switch is off and "+why, zap.String("source", what))
		return nil
	}
	if ok, why := t.available(); !ok {
		return refuse(why)
	}
	if p := rec.State.RouteProblem(i); p != "" {
		return refuse("its route cannot be applied: " + p)
	}
	t.round(ctx)
	deadline := time.Now().Add(t.o.GateTimeout)
	nextRound := time.Now().Add(2 * time.Second)
	for !t.inPlace(rec, i) {
		if time.Now().After(deadline) {
			return refuse("the tunnel daemon did not report its rules in place within " + t.o.GateTimeout.String())
		}
		select {
		case <-ctx.Done():
			return refuse("its start was cancelled before its rules were in place")
		case <-time.After(250 * time.Millisecond):
		}
		if time.Now().After(nextRound) {
			t.round(ctx) // the daemon may need starting again
			nextRound = time.Now().Add(2 * time.Second)
		}
		t.readStatus()
	}
	return nil
}

// guard is the kill switch for modules that run: one whose kill-switch route stays unpinned for GateTimeout is
// paused, and unpaused once it is pinned again (or the route went), unless the firewall is down.
func (t *tunnels) guard(ctx context.Context) {
	rec, err := t.record()
	if err != nil || rec == nil {
		return // a damaged record: no start, revival or unpause happens meanwhile (holds); the round logs it
	}
	t.r.wantMu.Lock()
	ids := slices.Sorted(maps.Keys(t.r.want))
	t.r.wantMu.Unlock()
	now := t.r.now()
	t.mu.Lock()
	first := t.paused == nil
	t.mu.Unlock()
	if first {
		p := t.pausedAtStart(ctx, rec)
		t.mu.Lock()
		if t.paused == nil {
			t.paused = p
		}
		t.mu.Unlock()
	}
	running := map[string]bool{}
	for _, id := range ids {
		running[id] = true
		i, r, ok := firstRoute(rec, tunnel.ModuleSource(id))
		held := ok && r.KillSwitch && !t.inPlace(rec, i)
		t.mu.Lock()
		since, seen := t.unpinned[id]
		paused := t.paused[id]
		switch {
		case !held:
			delete(t.unpinned, id)
		case !seen:
			t.unpinned[id] = now
		}
		t.mu.Unlock()
		switch {
		case !held && paused && !t.r.fwDown.Load():
			t.setPaused(ctx, id, false)
		case held && seen && !paused && now.Sub(since) >= t.o.GateTimeout:
			t.setPaused(ctx, id, true)
		}
	}
	t.mu.Lock()
	for id := range t.unpinned {
		if !running[id] {
			delete(t.unpinned, id)
		}
	}
	t.mu.Unlock()
}

// pausedAtStart are the modules with a kill-switch route whose containers a deployer before this one left paused.
func (t *tunnels) pausedAtStart(ctx context.Context, rec *tunnelRecord) map[string]bool {
	out := map[string]bool{}
	cs, err := t.h.owned(ctx, nil)
	if err != nil {
		return out
	}
	for _, c := range cs {
		id := c.Labels[LabelModule]
		if _, r, ok := firstRoute(rec, tunnel.ModuleSource(id)); ok && r.KillSwitch && c.State == container.StatePaused {
			out[id] = true
		}
	}
	return out
}

// setPaused pauses or unpauses the main and process containers of module id.
func (t *tunnels) setPaused(ctx context.Context, id string, pause bool) {
	cs, err := t.h.owned(ctx, map[string]string{LabelModule: id})
	if err != nil {
		t.log.Error("list a module's containers", zap.String("module", id), zap.Error(err))
		return
	}
	for _, c := range cs {
		role := c.Labels[LabelRole]
		if c.Labels[LabelSandbox] != "" || (role != RoleMain && role != RoleProcess) {
			continue
		}
		switch {
		case pause && c.State == container.StateRunning:
			_, err = t.h.docker.ContainerPause(ctx, c.ID, client.ContainerPauseOptions{})
		case !pause && c.State == container.StatePaused:
			_, err = t.h.docker.ContainerUnpause(ctx, c.ID, client.ContainerUnpauseOptions{})
		default:
			continue
		}
		if err != nil && !cerrdefs.IsNotFound(err) {
			t.log.Error("pause or unpause a module's container for its kill switch", zap.String("container",
				firstName(c.Names)), zap.Bool("pause", pause), zap.Error(err))
		}
	}
	t.mu.Lock()
	if pause {
		t.paused[id] = true
	} else {
		delete(t.paused, id)
	}
	t.mu.Unlock()
	if pause {
		t.log.Error("a module's kill-switch route is not pinned: its containers are paused until it is",
			zap.String("module", id))
	} else {
		t.log.Warn("a module's containers run again: its kill switch is satisfied", zap.String("module", id))
	}
}
