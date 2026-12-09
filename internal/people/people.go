// Package people erases an account from every module the account used before the gatekeeper deletes its rows.
// Eraser is the people.Eraser of MCP Gatekeeper's people service,
// which keeps the accounts, members, invites, connections and the audit API. PersonEraser erases one person who
// was removed, disabled or reached the end of their term from the modules of their account.
package people

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
)

// ErrModuleGone is the Err of a *ModuleError for a module the account has a switch row for and the registry no longer
// has (removed with its data kept, or no longer reported by the deployer). Its data may still hold the account, so
// the account is kept until the module is deployed again and erases it (a later removal with wipe deletes the
// module's switch rows, so it never blocks again).
var ErrModuleGone = errors.New("people: the module is not deployed, but its data may be kept")

// reasonNotDeployed tells the SPA why a delete failed when the module is not deployed.
const reasonNotDeployed = "not_deployed"

// ModuleError is a module that did not erase an account: the account is kept, and deleting it again retries.
type ModuleError struct {
	Module core.ModuleID
	Err    error
}

func (e *ModuleError) Error() string {
	return fmt.Sprintf("people: module %s did not erase the account: %v", e.Module, e.Err)
}

func (e *ModuleError) Unwrap() error { return e.Err }

// Eraser asks the modules to erase an account; it is safe for concurrent use.
type Eraser struct {
	st      core.Store
	caller  core.ModuleCaller
	modules core.ModuleRegistry
	log     *zap.Logger
	now     core.Clock
}

var _ gkpeople.Eraser = (*Eraser)(nil)

// Params is what the fx module needs.
type Params struct {
	fx.In

	Store   core.Store
	Caller  core.ModuleCaller
	Modules core.ModuleRegistry
	Log     *zap.Logger
	Clock   core.Clock  `optional:"true"`
	Hub     []HubEraser `group:"person_erasers"`
}

// Module provides *Eraser and *PersonEraser, and runs the PersonEraser's queue while the app runs. It needs
// core.Store, core.ModuleCaller, core.ModuleRegistry and a *zap.Logger; a core.Clock is optional.
var Module = fx.Module("people",
	fx.Provide(
		func(p Params) *Eraser { return New(p.Store, p.Caller, p.Modules, p.Log.Named("people"), p.Clock) },
		func(p Params) *PersonEraser {
			return NewPersonEraser(p.Store, p.Caller, p.Modules, p.Log.Named("people"), p.Clock,
				PersonEraserOptions{Hub: p.Hub})
		},
	),
	fx.Invoke(func(lc fx.Lifecycle, e *PersonEraser) { lc.Append(fx.Hook{OnStart: e.OnStart, OnStop: e.OnStop}) }),
)

// New returns an Eraser. A nil clock is the system clock; a nil logger discards.
func New(st core.Store, caller core.ModuleCaller, mods core.ModuleRegistry, log *zap.Logger, clock core.Clock) *Eraser {
	if log == nil {
		log = zap.NewNop()
	}
	if clock == nil {
		clock = time.Now
	}
	return &Eraser{st: st, caller: caller, modules: mods, log: log, now: func() time.Time { return clock().UTC() }}
}

// EraseAccount erases account a, deleted by actor, from every module the account has a switch row for (on, off or
// only configured), in parallel. Their switches are turned off first, so no assistant writes new data into a module
// that has already erased it. A module the registry no longer has fails closed with ErrModuleGone: it may
// have been removed with its data kept, and nothing would ever ask it to erase the account once the switch rows are
// gone. The modules that are there erase the account even then: deleting again only retries the rest.
//
// On success the detail is {"modules": the erased ids, sorted}. A failure is a *gkpeople.EraseError: its detail
// names the first failed module by id (and "reason": "not_deployed" for a module that is gone), and its error is
// the 502 upstream answer with the same fields; the *ModuleError is in its chain too.
func (e *Eraser) EraseAccount(ctx context.Context, a core.AccountID, actor core.PersonID) (map[string]string, error) {
	ams, err := e.st.Modules().ListAccountModules(ctx, a)
	if err != nil {
		return nil, fmt.Errorf("people: list the switches: %w", err)
	}
	now := e.now()
	var targets []core.ModuleID
	var failed []*ModuleError
	for _, am := range ams {
		if am.Enabled {
			am.Enabled, am.UpdatedAt = false, now
			if err := e.st.Modules().SetAccountModule(ctx, am); err != nil {
				return nil, fmt.Errorf("people: switch %s off: %w", am.ModuleID, err)
			}
		}
		if _, _, err := e.modules.Get(ctx, am.ModuleID); errors.Is(err, core.ErrNotFound) {
			failed = append(failed, &ModuleError{Module: am.ModuleID, Err: ErrModuleGone})
			continue
		} else if err != nil {
			return nil, fmt.Errorf("people: module %s: %w", am.ModuleID, err)
		}
		targets = append(targets, am.ModuleID)
	}
	failed = append(failed, e.eraseEverywhere(ctx, a, actor, targets)...)
	if len(failed) > 0 {
		slices.SortFunc(failed, func(x, y *ModuleError) int { return cmp.Compare(x.Module, y.Module) })
		return nil, refusal(failed[0])
	}
	return map[string]string{"modules": joinIDs(targets)}, nil
}

// eraseEverywhere asks every module of ids to erase account a, in parallel, and returns the failures.
func (e *Eraser) eraseEverywhere(ctx context.Context, a core.AccountID, actor core.PersonID,
	ids []core.ModuleID) []*ModuleError {
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() { errs[i] = e.caller.DeleteAccount(ctx, id, a, actor) })
	}
	wg.Wait()
	var failed []*ModuleError
	for i, err := range errs {
		if err != nil {
			e.log.Warn("people: a module did not erase an account", zap.String("module", string(ids[i])),
				zap.String("account", string(a)), zap.Error(err))
			failed = append(failed, &ModuleError{Module: ids[i], Err: err})
		}
	}
	return failed
}

// refusal is the gatekeeper's answer to a module that did not erase the account: the audit detail and the 502
// upstream answer {"error","message","module"[,"reason"]}.
func refusal(me *ModuleError) error {
	detail := map[string]string{"module": string(me.Module)}
	msg := "the module " + string(me.Module) + " did not erase the account; try again later"
	if errors.Is(me, ErrModuleGone) {
		detail["reason"] = reasonNotDeployed
		msg = "the module " + string(me.Module) + " is not deployed, but it may still hold the family's data; the " +
			"hub's superadmin can erase that module's data or deploy it again, then try again"
	}
	answer := &gkpeople.APIError{Status: http.StatusBadGateway, Code: "upstream", Message: msg, Extra: maps.Clone(detail)}
	return &gkpeople.EraseError{Detail: detail, Err: failure{answer: answer, module: me}}
}

// failure is the error of a refusal: the answer for the client and the module that failed, both in its chain.
type failure struct {
	answer *gkpeople.APIError
	module *ModuleError
}

func (f failure) Error() string   { return f.module.Error() }
func (f failure) Unwrap() []error { return []error{f.answer, f.module} }

func joinIDs(ids []core.ModuleID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = string(id)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}
