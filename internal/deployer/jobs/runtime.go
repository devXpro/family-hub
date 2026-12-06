package jobs

import (
	"context"
	"io"
	"strconv"

	"github.com/devXpro/family-hub/pkg/contract"
)

// Spec is one version of a module as the runtime runs it.
type Spec struct {
	ID       string // the manifest id, e.g. "school"
	Repo     string // "github.com/owner/name"
	Path     string // the module's directory in the repo; "" is the root
	Commit   string // the 40-character commit
	Image    string // build.Tag(ID, Commit): fh-mod-<id>:<commit12>; in a sandbox, the job's build (build.Request.Image)
	Manifest contract.Manifest
}

// Upstream is the module's base URL on its network, as the hub calls it: http://fh-mod-<id>:<http.port>.
func (s Spec) Upstream() string {
	return "http://fh-mod-" + s.ID + ":" + strconv.Itoa(s.Manifest.HTTP.Port)
}

// Runtime runs module containers under the profile of docs/SECURITY.md §5; internal/deployer/runtime
// implements it. The runner makes one call at a time per module, with one exception: at shutdown it cancels the
// running jobs, waits up to 15 s for them, and then calls Stop for every module even if a canceled call has not
// returned yet. Calls honour their context. The main container of a module must answer at Spec.Upstream on the
// network fh-mod-<id>, which the hub joins.
//
// Errors must never hold secret values; they end up in job steps.
type Runtime interface {
	// Reconcile is called with every module of state.json before the runtime has to start, sandbox or swap
	// anything after the deployer starts: it applies the firewall, ensures the networks (and the hub on them) and
	// removes leftovers such as the sandboxes of a crashed run or containers of modules that are not in the state.
	// It must be idempotent: after a failure the runner calls it again before the next start, sandbox or swap.
	Reconcile(ctx context.Context, modules []Spec) error

	// Sandbox runs m with the §5.8 profile on an internal network without egress, with an empty temporary data
	// directory and a sandbox signer, runs pkg/conformance against it and removes all of it again. It writes the
	// conformance report to log, never the container's own output, and returns an error when a check fails.
	Sandbox(ctx context.Context, m Spec, log Log) error

	// Swap replaces cur (nil on a first deploy) with next: it stops cur with 30 s of grace, starts next and waits
	// up to 60 s for its health check. When next fails, Swap removes next's containers, starts cur again and
	// reports in restored whether cur runs again.
	Swap(ctx context.Context, cur *Spec, next Spec, log Log) (restored bool, err error)

	// Start starts m (its database, its main container and its processes) and waits up to 60 s for its health
	// check. Containers of m that already run are left alone.
	Start(ctx context.Context, m Spec) error

	// Stop stops m with 30 s of grace, its database last. Stopping a module that does not run is not an error.
	Stop(ctx context.Context, m Spec) error

	// Remove stops m and removes its containers and networks. With wipeData it also deletes data/modules/<id>
	// and the module's secrets; without, both stay for a later deploy of the same id. For an id the runner has no
	// record of, but kept data of, it calls Remove(Spec{ID: id}, true): only ID is set, and the runtime must delete
	// data/modules/<id>, the module's secrets and its database's passwords from the id alone.
	Remove(ctx context.Context, m Spec, wipeData bool) error

	// SetSecrets stores values as manifest secrets of m, one file per name in the module's secrets directory,
	// creating or replacing them. The runner has checked the names against m.Manifest.Secrets. A module that
	// reads its secrets only at start sees the new values after its next start.
	SetSecrets(ctx context.Context, m Spec, values map[string]string) error
}

// CrashReporter is implemented by a Runtime that knows when a module crash-loops. The runner asks it on
// every Modules and Module call, so it must be cheap and must never call back into the runner. While Crashing is
// true, a module whose record says running is shown as failed. A Runtime without it never shows a module as
// crashing. (It is not part of Runtime yet so the runtime package keeps compiling until it implements it.)
type CrashReporter interface {
	// Crashing reports whether module id restarted too often lately: after 3 restarts in 10 minutes, until it has
	// run for 10 minutes again.
	Crashing(id string) bool
}

// FirewallGuard is implemented by a Runtime that pauses the modules while its firewall cannot be applied.
// While FirewallDown returns an error the runner launches no deploy, rollback or start, every step that builds or
// starts a module fails with it, and a module whose record says running is shown as failed. Like Crashing it must
// be cheap and must never call back into the runner.
type FirewallGuard interface {
	FirewallDown() error
}

// Log is a job's log: build and check output only, never a container's own output. Every write is redacted.
type Log interface {
	io.Writer
	// Redact adds values that must never appear in the log; output already written is redacted too.
	Redact(values ...string)
}
