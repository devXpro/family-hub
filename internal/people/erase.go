package people

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// Audit actions of the person erases (account audit; the target is the person).
const (
	ActionPersonErase     = "person.erase"      // every module of the account erased the person
	ActionPersonEraseFail = "person.erase.fail" // a round failed; it is tried again (audited at attempts 1, 2, 4, 8…)
)

// HubEraser erases the hub's own data of person p of account a; it may run again for the same person.
type HubEraser interface {
	ErasePerson(ctx context.Context, a core.AccountID, p core.PersonID) error
}

// PersonEraserOptions tune the queue. The zero value is the production setting.
type PersonEraserOptions struct {
	Every      time.Duration // how often the due erases are worked; 0 means 10 s
	SweepEvery time.Duration // how often people are checked for an end of access; 0 means 1 min
	Batch      int           // erases worked per round at most; 0 means 20
	RetryFirst time.Duration // the delay after the first failed round, doubled each time; 0 means 30 s
	RetryMax   time.Duration // the longest delay; 0 means 1 h
	// Hub are the hub's own parts of a person (the notification service's devices, switches and open items),
	// erased at every round before the modules are asked; a failure fails the round, which is tried again at the next
	// tick.
	Hub []HubEraser
}

func (o PersonEraserOptions) withDefaults() PersonEraserOptions {
	o.Every = cmp.Or(o.Every, 10*time.Second)
	o.SweepEvery = cmp.Or(o.SweepEvery, time.Minute)
	o.Batch = cmp.Or(o.Batch, 20)
	o.RetryFirst = cmp.Or(o.RetryFirst, 30*time.Second)
	o.RetryMax = cmp.Or(o.RetryMax, time.Hour)
	return o
}

// PersonEraser erases a person who left their account from the account's modules: it works the queue of
// core.PersonErase, which the store fills when a person is removed and Sweep fills when a person is disabled or past
// their access term. Each module of the account that declares person_delete gets DELETE /hub/v1/person/{person}
// until it answers 2xx; a module that fails, is stopped or is not deployed is asked again later, with a delay that
// doubles up to RetryMax, and the failure is audited. Modules that answered are not asked again.
type PersonEraser struct {
	st      core.Store
	caller  core.ModuleCaller
	modules core.ModuleRegistry
	log     *zap.Logger
	now     core.Clock
	opts    PersonEraserOptions

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	swept  time.Time
}

// NewPersonEraser returns a PersonEraser. A nil clock is the system clock; a nil logger discards.
func NewPersonEraser(st core.Store, caller core.ModuleCaller, mods core.ModuleRegistry, log *zap.Logger,
	clock core.Clock, o PersonEraserOptions) *PersonEraser {
	if log == nil {
		log = zap.NewNop()
	}
	if clock == nil {
		clock = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &PersonEraser{st: st, caller: caller, modules: mods, log: log,
		now: func() time.Time { return clock().UTC() }, opts: o.withDefaults(), ctx: ctx, cancel: cancel}
}

// OnStart runs a round now and then every Every, in the background, until OnStop.
func (e *PersonEraser) OnStart(context.Context) error {
	e.wg.Go(func() {
		t := time.NewTicker(e.opts.Every)
		defer t.Stop()
		for {
			if err := e.Run(e.ctx); err != nil && e.ctx.Err() == nil {
				e.log.Warn("people: a round of person erases failed", zap.Error(err))
			}
			select {
			case <-e.ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return nil
}

// OnStop stops the background work and waits for it.
func (e *PersonEraser) OnStop(ctx context.Context) error {
	e.cancel()
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run is one round: Sweep when SweepEvery has passed since the last one, then up to Batch due erases. It is not
// safe to run concurrently with itself (OnStart runs it from one goroutine).
func (e *PersonEraser) Run(ctx context.Context) error {
	now := e.now()
	if now.Sub(e.swept) >= e.opts.SweepEvery {
		if err := e.Sweep(ctx); err != nil {
			return err
		}
		e.swept = now
	}
	due, err := e.st.PersonErases().ListDue(ctx, now, e.opts.Batch)
	if err != nil {
		return fmt.Errorf("people: list the due person erases: %w", err)
	}
	var errs []error
	for _, pe := range due {
		if err := e.erase(ctx, pe); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Sweep queues the erase of every person who is not active (disabled, or past their access term) and has none yet,
// and drops the erase of a person whose access was given back, so that a later end erases them again.
func (e *PersonEraser) Sweep(ctx context.Context) error {
	now := e.now()
	accounts, err := e.st.Accounts().List(ctx)
	if err != nil {
		return fmt.Errorf("people: list the accounts: %w", err)
	}
	for _, a := range accounts {
		people, err := e.st.People().ListByAccount(ctx, a.ID)
		if err != nil {
			return fmt.Errorf("people: list the people of an account: %w", err)
		}
		for _, p := range people {
			cur, err := e.st.PersonErases().Get(ctx, p.ID)
			has := err == nil
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				return fmt.Errorf("people: get a person erase: %w", err)
			}
			switch {
			case !p.Active(now) && !has:
				if err := e.st.PersonErases().Put(ctx, core.PersonErase{Person: p.ID, Account: p.AccountID,
					Reason: core.EraseInactive, CreatedAt: now}); err != nil {
					return fmt.Errorf("people: queue a person erase: %w", err)
				}
				e.log.Info("people: a person's access ended; erasing them from the modules",
					zap.String("account", string(p.AccountID)), zap.String("person", string(p.ID)))
			case p.Active(now) && has && cur.Reason == core.EraseInactive:
				if err := e.st.PersonErases().Delete(ctx, p.ID); err != nil {
					return fmt.Errorf("people: drop a person erase: %w", err)
				}
			}
		}
	}
	return nil
}

// erase asks every module of the account that has not erased the person yet, in parallel, and records the round.
func (e *PersonEraser) erase(ctx context.Context, pe core.PersonErase) error {
	for _, h := range e.opts.Hub {
		if err := h.ErasePerson(ctx, pe.Account, pe.Person); err != nil {
			return fmt.Errorf("people: erase the hub's own data of a person: %w", err)
		}
	}
	ams, err := e.st.Modules().ListAccountModules(ctx, pe.Account)
	if err != nil {
		return fmt.Errorf("people: list the switches: %w", err)
	}
	var targets []core.ModuleID
	var failed []*ModuleError
	for _, am := range ams {
		if slices.Contains(pe.Done, am.ModuleID) {
			continue
		}
		_, man, err := e.modules.Get(ctx, am.ModuleID)
		switch {
		case errors.Is(err, core.ErrNotFound):
			// Removed with its data kept: it may still hold the person, so ask again once it is deployed.
			failed = append(failed, &ModuleError{Module: am.ModuleID, Err: ErrModuleGone})
		case err != nil:
			failed = append(failed, &ModuleError{Module: am.ModuleID, Err: err})
		case man.PersonDelete:
			targets = append(targets, am.ModuleID)
		}
	}
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, m := range targets {
		wg.Go(func() { errs[i] = e.caller.DeletePerson(ctx, m, pe.Account, pe.Person) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			failed = append(failed, &ModuleError{Module: targets[i], Err: err})
			continue
		}
		pe.Done = append(pe.Done, targets[i])
	}
	slices.Sort(pe.Done)
	slices.SortFunc(failed, func(x, y *ModuleError) int { return cmp.Compare(x.Module, y.Module) })
	return e.record(ctx, pe, failed)
}

// record writes the outcome of a round, in a transaction, unless the erase was replaced meanwhile (the person was
// removed while an erase of their end of access ran): the new one does its own rounds.
func (e *PersonEraser) record(ctx context.Context, pe core.PersonErase, failed []*ModuleError) error {
	now := e.now()
	detail := map[string]string{"reason": pe.Reason, "modules": joinIDs(pe.Done)}
	entry := core.AuditEntry{At: now, AccountID: pe.Account, Action: ActionPersonErase, Target: string(pe.Person),
		Detail: detail}
	if len(failed) == 0 {
		pe.Finished = &now
	} else {
		pe.Attempts++
		pe.NextAt = now.Add(e.retryDelay(pe.Attempts))
		pe.LastError = failed[0].Error()
		detail["module"] = string(failed[0].Module)
		detail["attempt"] = strconv.Itoa(pe.Attempts)
		if errors.Is(failed[0], ErrModuleGone) {
			detail["cause"] = reasonNotDeployed
		}
		entry.Action = ActionPersonEraseFail
		for _, f := range failed {
			e.log.Warn("people: a module did not erase a person; trying again later",
				zap.String("module", string(f.Module)), zap.String("account", string(pe.Account)),
				zap.String("person", string(pe.Person)), zap.Int("attempt", pe.Attempts),
				zap.Time("next_at", pe.NextAt), zap.Error(f.Err))
		}
	}
	return e.st.Tx(ctx, func(ctx context.Context) error {
		cur, err := e.st.PersonErases().Get(ctx, pe.Person)
		if errors.Is(err, core.ErrNotFound) || err == nil && (cur.Reason != pe.Reason ||
			!cur.CreatedAt.Equal(pe.CreatedAt)) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("people: get a person erase: %w", err)
		}
		if len(failed) == 0 && pe.Reason == core.EraseRemoved {
			err = e.st.PersonErases().Delete(ctx, pe.Person)
		} else {
			err = e.st.PersonErases().Put(ctx, pe)
		}
		if err != nil {
			return fmt.Errorf("people: record a person erase: %w", err)
		}
		for _, m := range pe.Done { // a module that erased the person holds no setup of theirs any more
			if err := e.st.PersonSetups().Delete(ctx, pe.Account, m, pe.Person); err != nil {
				return fmt.Errorf("people: drop a person setup: %w", err)
			}
		}
		if len(failed) > 0 && pe.Attempts&(pe.Attempts-1) != 0 {
			return nil // audit the failures at attempts 1, 2, 4, 8…: a module down for days writes a handful
		}
		return e.st.Audit().Append(ctx, entry)
	})
}

// retryDelay is the delay after the n-th failed round: RetryFirst, doubled each time, at most RetryMax.
func (e *PersonEraser) retryDelay(n int) time.Duration {
	d := e.opts.RetryFirst
	for i := 1; i < n && d < e.opts.RetryMax; i++ {
		d *= 2
	}
	return min(d, e.opts.RetryMax)
}
