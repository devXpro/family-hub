package runtime

import (
	"context"
	"errors"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"
)

// The firewall fails closed. When the supervisor cannot apply it again, the modules must not run on
// without it, so their containers are paused: Docker freezes every process of a paused container, which then sends
// nothing, yet keeps its memory, files and networks, so unpausing it loses nothing. This holds whatever broke the
// host's tables, needs no iptables, and is undone by one call. Paused are the stack's running main, process and
// worker containers and the containers on the build network (the modules' BuildKit); databases and sandboxes keep
// running, their networks are internal. Every failed recheck pauses again what runs meanwhile; the first successful
// apply, and the deployer's next start, unpause them, but for a worker the deployer that runs did not start: the next
// deployer removes every worker before its first apply (removeLeftoverWorkers). Until then the supervisor restarts nothing, Start and Swap
// refuse, no worker starts, and the jobs runner (jobs.FirewallGuard) starts no deploy, rollback or start and shows
// running modules as failed, which the hub's module list and its alerts see. A module stopped meanwhile is killed at
// once (Runtime.down).

// errFirewallDown is FirewallDown's answer while the modules are paused.
var errFirewallDown = errors.New("the firewall could not be applied again: the modules are paused until it is " +
	"(the deployer's log says why)")

// FirewallDown returns an error while the modules are paused because the firewall could not be applied again. It
// is cheap and takes no lock (jobs.FirewallGuard).
func (r *Runtime) FirewallDown() error {
	if r.fwDown.Load() {
		return errFirewallDown
	}
	return nil
}

// pauseModules pauses what runs of the modules after a failed apply.
func (r *Runtime) pauseModules(ctx context.Context) {
	if !r.fwDown.Swap(true) {
		r.log.Error("the firewall is down: the modules are paused until it is applied again")
	}
	for _, c := range r.fenced(ctx, container.StateRunning) {
		if _, err := r.h.docker.ContainerPause(ctx, c.ID, client.ContainerPauseOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
			r.log.Error("pause a container while the firewall is down", zap.String("container", firstName(c.Names)), zap.Error(err))
		}
	}
}

// resumeModules unpauses them once the firewall is in place. A container that stays paused is tried again by the
// next successful apply.
func (r *Runtime) resumeModules(ctx context.Context) {
	var resume []container.Summary
	for _, c := range r.fenced(ctx, container.StatePaused) {
		if c.Labels[LabelRole] == RoleWorker {
			if _, own := r.h.workers.get(c.Labels[LabelWorkerID]); !own {
				continue // not in the record, so not in the firewall: a leftover, which goes (removeLeftoverWorkers)
			}
		} else if r.tun.holds(c.Labels[LabelModule]) {
			continue // its kill-switch route is not pinned: the tunnels' guard unpauses it (tunnels_gate.go)
		}
		resume = append(resume, c)
	}
	if len(resume) > 0 {
		// What flushed the firewall may have flushed the tunnels' chains too: the daemon reads its config again at once
		// and puts them back within a second, not at its next round.
		r.tun.redo()
	}
	for _, c := range resume {
		if _, err := r.h.docker.ContainerUnpause(ctx, c.ID, client.ContainerUnpauseOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
			r.log.Error("unpause a container", zap.String("container", firstName(c.Names)), zap.Error(err))
		}
	}
	if r.fwDown.Swap(false) {
		r.log.Warn("the firewall is in place again: the modules run again")
	}
}

// fenced lists, in the given state, the containers a missing firewall would leave unfiltered: this stack's main,
// process and worker containers (not the sandboxes' or the databases') and those on the build network.
func (r *Runtime) fenced(ctx context.Context, state container.ContainerState) []container.Summary {
	var out []container.Summary
	seen := map[string]bool{}
	add := func(c container.Summary) {
		if c.State == state && !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c)
		}
	}
	if stack, err := r.h.known(); err == nil && stack != "" {
		cs, err := r.h.owned(ctx, nil)
		if err != nil {
			r.log.Error("list the module containers", zap.Error(err))
		}
		for _, c := range cs {
			role := c.Labels[LabelRole]
			if c.Labels[LabelSandbox] == "" && (role == RoleMain || role == RoleProcess || role == RoleWorker) {
				add(c)
			}
		}
	}
	res, err := r.h.docker.ContainerList(ctx, client.ContainerListOptions{All: true,
		Filters: make(client.Filters).Add("network", r.h.cfg.BuildNetwork)})
	if err != nil {
		r.log.Error("list the containers on the build network", zap.Error(err))
	}
	self := r.h.selfInfo().ID
	for _, c := range res.Items {
		if c.ID != self { // the deployer never joins it; never pause it all the same
			add(c)
		}
	}
	return out
}
