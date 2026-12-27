package runtime

// The workers' egress through the tunnels (WorkerEgress). The hub puts a worker's route (source {"worker": id}) in the
// desired tunnel state before it asks for the worker, and sends the state again without it once the worker went. The
// route of a worker's /32 comes before its module's /24 (tunnel.PrioWorker): a family's tunnel beats the hub's.

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// tunnelEgress is the tunnels' part in the workers' lives.
type tunnelEgress struct{ t *tunnels }

// Prepare runs once the worker's address is allocated and the firewall's rules for it are in place, before its
// container exists:
//   - a worker whose route the state holds waits for its rule as a module's start does (gate): pinned with the kill
//     switch on, else it does not start; with the kill switch off it starts without the rule after the timeout;
//   - a worker the hub sent through a tunnel whose route the state does not hold does not start: nothing here would
//     keep its traffic in that tunnel;
//   - a worker without a route goes direct, once no rule of an earlier worker's route is left on its address.
//
// A record that cannot be read refuses every worker, as it refuses every module's start: it might hold a kill-switch
// route for the worker.
func (e tunnelEgress) Prepare(ctx context.Context, w WorkerNet) error {
	src := tunnel.WorkerSource(w.ID)
	rec, err := e.t.record()
	if err != nil {
		return fmt.Errorf("%w: worker %s does not start while the tunnels' record cannot be read (%w)", core.ErrConflict,
			w.ID, err)
	}
	if _, _, ok := firstRoute(rec, src); ok {
		if err := e.t.gate(ctx, src); err != nil {
			return fmt.Errorf("%w: %w", core.ErrConflict, err) // the hub tells the module why
		}
		return nil
	}
	if w.Route != nil && w.Route.Tunnel != "" {
		why := "the deployer's tunnel state holds no route of it"
		if !active(rec) {
			why = "this deployer runs no tunnels"
		}
		return fmt.Errorf("%w: worker %s is to go through the tunnel %s, and %s", core.ErrConflict, w.ID,
			w.Route.Tunnel, why)
	}
	return e.t.unrouted(ctx, rec, netip.PrefixFrom(w.IP, 32))
}

// Release runs once the worker's container is gone: its address no longer resolves, so the next round drops the
// rule of its route.
func (e tunnelEgress) Release(context.Context, string) error {
	e.t.poke()
	return nil
}

// unrouted waits, on a host with tunnels, until no rule of the daemon's routes the worker address p any more. A worker
// that went leaves its route's rule until the daemon's next round, and its address is free at once: a new worker
// there must not leave through the tunnel of the old one (another family's, perhaps). It returns at once when neither
// the config last written nor the daemon's last status names p; else it runs a round and waits up to GateTimeout for
// the daemon that runs to report the config now written, without p and without an error. rec is the tunnels' record.
func (t *tunnels) unrouted(ctx context.Context, rec *tunnelRecord, p netip.Prefix) error {
	if !active(rec) {
		return nil
	}
	t.mu.Lock()
	stale := routesTo(t.written, p) || t.status != nil && reportsTo(t.status, p)
	t.mu.Unlock()
	if !stale {
		return nil
	}
	t.round(ctx)
	deadline := time.Now().Add(t.o.GateTimeout)
	for !t.cleared(p) {
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: the tunnel daemon did not drop the route of an earlier worker on %s within %s",
				core.ErrConflict, p.Addr(), t.o.GateTimeout)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: the start was cancelled before the route of an earlier worker on %s was dropped",
				core.ErrConflict, p.Addr())
		case <-time.After(250 * time.Millisecond):
		}
		t.readStatus()
	}
	return nil
}

// cleared tells whether the daemon that runs reported, without a route of p and without a rule of p left behind
// (as inPlace, by what concerns p only: an error of the daemon's that is not p's does not hold it up), a config that
// dropped p's route or came after it (seqOf), and the config last written does not route p.
func (t *tunnels) cleared(p netip.Prefix) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.status
	return t.written != nil && !routesTo(t.written, p) && st != nil && t.instance != "" &&
		st.Instance == t.instance && st.Seq >= t.seqOf(p) && !st.RulesUnread && !slices.Contains(st.Leftover, p) &&
		!reportsTo(st, p)
}

// routesTo tells whether config c routes source p.
func routesTo(c *tunnel.Config, p netip.Prefix) bool {
	if c == nil {
		return false
	}
	for _, r := range c.Routes {
		if r.Source == p {
			return true
		}
	}
	return false
}

// reportsTo tells whether the daemon's status st has a route of source p.
func reportsTo(st *tunnel.DaemonStatus, p netip.Prefix) bool {
	for _, r := range st.Routes {
		if r.Source == p {
			return true
		}
	}
	return false
}
