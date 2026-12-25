package modules

import (
	"context"

	"github.com/devXpro/family-hub/internal/core"
)

// Drainer lets a module's workers go before a job replaces or stops its containers (internal/workers): Drain asks
// the module to release each one and returns once they are gone or their grace is over; the func it returns is
// called when the job has ended (or could not start), and until then the module gets no new worker. Forget deletes
// what the workers keep of a module whose data is gone (the superadmin's limits of its kinds). Without a Drainer the
// jobs run as they always did.
type Drainer interface {
	Drain(ctx context.Context, id core.ModuleID, action string) (done func())
	Forget(ctx context.Context, id core.ModuleID) error
}

// SetDrainer sets the Drainer the jobs that replace or stop a module's containers go through. Set it before the hub
// serves.
func (s *Service) SetDrainer(d Drainer) { s.drainer = d }

// drainingActions are the jobs that replace or stop a module's containers: a deploy (an update), a rollback, a
// stop and a removal. A start leaves what runs alone.
var drainingActions = map[string]bool{ActionDeploy: true, ActionRollback: true, ActionStop: true, ActionRemove: true}

// drain runs the Drainer for a job of action on module id, and returns what to call once the job has ended.
func (s *Service) drain(ctx context.Context, action string, id core.ModuleID) func() {
	if s.drainer == nil || !drainingActions[action] {
		return func() {}
	}
	return s.drainer.Drain(ctx, id, action)
}
