// Package modules is the hub's module registry (core.ModuleRegistry) and the superadmin's module flows.
//
// The deployer is the source of truth for what runs: the registry is a copy of its records in the ModuleStore,
// synced on start, after every job and every minute. Right after start the deployer may still be starting the modules
// again (it reports them stopped until then), so the sync runs at the job poll pace until it sees every module
// running, for at most a few minutes. The hub's own parts of a module record are kept across syncs:
// the visibility (which accounts may switch the module on) and the per-account switches. A module the deployer no
// longer knows is dropped from the registry and every grant of it is revoked.
package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ErrInvalid is wrapped by the errors of a request the service refuses before it reaches the deployer.
var ErrInvalid = errors.New("invalid")

// Audit actions of the module flows. Switches and setup are audited in the account; the rest are system entries.
const (
	ActionEnable   = "module.enable"
	ActionDisable  = "module.disable"
	ActionAccess   = "module.access" // who in the family may use a module changed (SetAccess)
	ActionDeploy   = "module.deploy"
	ActionRollback = "module.rollback"
	ActionStart    = "module.start"
	ActionStop     = "module.stop"
	ActionRemove   = "module.remove"
	// ActionRemoveDone and ActionRemoveFail end a removal with wipe: the job succeeded and the switch rows went, or it
	// failed and they stayed.
	ActionRemoveDone = "module.remove.done"
	ActionRemoveFail = "module.remove.fail"
	ActionSecrets    = "module.secrets"
	ActionVisibility = "module.visibility"
	ActionVanished   = "module.vanished" // the deployer stopped reporting a module the hub had
	// ActionToolsAdded: a new version of a module gained write tools. Informational: nothing is revoked.
	ActionToolsAdded = "module.tools.added"
)

// idPattern is a manifest id (§5.3).
var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// ValidID reports whether id can be a module id.
func ValidID(id core.ModuleID) bool { return idPattern.MatchString(string(id)) }

// Options tune the service. The zero value is the production setting.
type Options struct {
	SyncEvery time.Duration // the periodic sync; 0 means a minute
	// PollEvery is how often a started job is polled, and how often the registry is synced after start until every
	// module runs (see SettleFor); 0 means 2 s.
	PollEvery time.Duration
	// SettleFor caps the fast syncs after start: from then on only SyncEvery; 0 means 3 minutes.
	SettleFor  time.Duration
	JobTimeout time.Duration // a job is polled at most this long; 0 means 30 minutes
	// OnSync, when set, is called after every sync with its error (tests wait on it).
	OnSync func(error)
	// OnJobEnd, when set, is called when the hub stops watching a job, after its follow-up (a wipe's switch rows)
	// ran; a job that did not end comes with only its ID (tests wait on it).
	OnJobEnd func(deployapi.Job)
}

func (o Options) withDefaults() Options {
	if o.SyncEvery <= 0 {
		o.SyncEvery = time.Minute
	}
	if o.PollEvery <= 0 {
		o.PollEvery = 2 * time.Second
	}
	if o.SettleFor <= 0 {
		o.SettleFor = 3 * time.Minute
	}
	if o.JobTimeout <= 0 {
		o.JobTimeout = 30 * time.Minute
	}
	return o
}

// Service is the registry and the module flows. It is safe for concurrent use.
type Service struct {
	st   core.Store
	dep  core.Deployer
	log  *zap.Logger
	now  core.Clock
	opts Options

	syncMu sync.Mutex             // one sync, visibility change or removal at a time
	legacy map[core.ModuleID]bool // under syncMu: the modules whose legacy_rest was logged (warnLegacy)

	// What the bundle reads of the module records (bundleRecords), kept until a record is written: the service is the
	// only writer of the records, and every write moves recGen on.
	recMu   sync.Mutex
	recGen  uint64
	records *bundleRecords // read at recGen; nil: not read since the last write

	life    sync.Mutex
	ctx     context.Context // background work: the periodic sync and the job watchers
	cancel  context.CancelFunc
	stopped bool
	wg      sync.WaitGroup
	kicked  bool // a sync is queued

	drainer Drainer // the workers' part in a job (drain.go); nil: none
}

var _ core.ModuleRegistry = (*Service)(nil)

// New returns a Service. A nil clock is the system clock; a nil logger discards.
func New(st core.Store, dep core.Deployer, log *zap.Logger, clock core.Clock, o Options) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	if clock == nil {
		clock = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{st: st, dep: dep, log: log, now: func() time.Time { return clock().UTC() },
		opts: o.withDefaults(), legacy: map[core.ModuleID]bool{}, ctx: ctx, cancel: cancel}
}

// OnStart syncs now in the background and then every SyncEvery, until OnStop. The deployer may not be up yet, or
// still starting the modules again after its own restart: until a sync sees every module running, for at most
// SettleFor, the ticks come every PollEvery instead. A failed sync is logged and tried again on the next tick. A module
// that stays down shows as it is reported: the fast ticks only end sooner. The first round also resumes the wipes a
// previous run did not see to their end, again on every tick until that worked once.
func (s *Service) OnStart(context.Context) error {
	s.goBackground(func(ctx context.Context) {
		start := s.now()
		settling := true
		t := time.NewTicker(min(s.opts.PollEvery, s.opts.SyncEvery))
		defer t.Stop()
		resumed := false
		for {
			ok := s.syncLogged(ctx)
			if settling && (ok && s.allRunning(ctx) || s.now().Sub(start) >= s.opts.SettleFor) {
				settling = false
				t.Reset(s.opts.SyncEvery)
			}
			if !resumed {
				if err := s.resumeWipes(ctx); err != nil {
					if ctx.Err() == nil {
						s.log.Warn("modules: cannot resume pending wipes", zap.Error(err))
					}
				} else {
					resumed = true
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return nil
}

// OnStop stops the background work and waits for it.
func (s *Service) OnStop(ctx context.Context) error {
	s.life.Lock()
	s.stopped = true
	s.life.Unlock()
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// goBackground runs fn in a goroutine bound to the service's life; after OnStop it does nothing.
func (s *Service) goBackground(fn func(ctx context.Context)) {
	s.life.Lock()
	defer s.life.Unlock()
	if s.stopped {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn(s.ctx)
	}()
}

// Kick queues a sync in the background; kicks while one is queued fold into it.
func (s *Service) Kick() {
	s.life.Lock()
	if s.kicked {
		s.life.Unlock()
		return
	}
	s.kicked = true
	s.life.Unlock()
	s.goBackground(func(ctx context.Context) {
		s.life.Lock()
		s.kicked = false
		s.life.Unlock()
		s.syncLogged(ctx)
	})
}

// syncLogged syncs, logs a failure and reports whether the sync worked.
func (s *Service) syncLogged(ctx context.Context) bool {
	err := s.Sync(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("modules: sync with the deployer failed", zap.Error(err))
	}
	return err == nil
}

// allRunning reports whether every module of the registry runs; a store error counts as no.
func (s *Service) allRunning(ctx context.Context) bool {
	ms, err := s.st.Modules().List(ctx)
	return err == nil && !slices.ContainsFunc(ms, func(m core.Module) bool { return m.State != core.ModuleRunning })
}

// --- the registry (core.ModuleRegistry) ---

// Get implements core.ModuleRegistry: the module with its parsed manifest, or core.ErrNotFound.
func (s *Service) Get(ctx context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	m, err := s.st.Modules().Get(ctx, id)
	if err != nil {
		return core.Module{}, contract.Manifest{}, fmt.Errorf("modules: get %s: %w", id, err)
	}
	man, err := ManifestOf(m)
	if err != nil {
		return core.Module{}, contract.Manifest{}, err
	}
	return m, man, nil
}

// List implements core.ModuleRegistry.
func (s *Service) List(ctx context.Context) ([]core.Module, error) {
	ms, err := s.st.Modules().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list: %w", err)
	}
	return ms, nil
}

// bundleRecords implements bundleRegistry: the records as the bundle reads them, read again from the store after a
// write of any record. A read that a write overtook is served once and not kept.
func (s *Service) bundleRecords(ctx context.Context) (*bundleRecords, error) {
	s.recMu.Lock()
	if r := s.records; r != nil {
		s.recMu.Unlock()
		return r, nil
	}
	gen := s.recGen
	s.recMu.Unlock()
	all, err := s.st.Modules().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list the modules of the bundle: %w", err)
	}
	r := readBundleRecords(all)
	s.recMu.Lock()
	if s.recGen == gen {
		s.records = r
	}
	s.recMu.Unlock()
	return r, nil
}

// recordsChanged drops what bundleRecords kept: a module record was written.
func (s *Service) recordsChanged() {
	s.recMu.Lock()
	s.recGen++
	s.records = nil
	s.recMu.Unlock()
}

// Enabled implements core.ModuleRegistry: the module exists, is visible to account a, and a switched it on.
func (s *Service) Enabled(ctx context.Context, a core.AccountID, id core.ModuleID) (bool, error) {
	am, ok, err := s.visibleSwitch(ctx, a, id)
	return ok && am.Enabled, err
}

// ManifestOf parses the manifest a module record keeps as JSON.
func ManifestOf(m core.Module) (contract.Manifest, error) {
	var man contract.Manifest
	if err := json.Unmarshal(m.Manifest, &man); err != nil {
		return contract.Manifest{}, fmt.Errorf("modules: the manifest of %s: %w", m.ID, err)
	}
	return man, nil
}

// Visible reports whether account a may switch module m on.
func Visible(m core.Module, a core.AccountID) bool {
	return m.Visibility.All || slices.Contains(m.Visibility.Accounts, a)
}

// --- per-account switches ---

// Switches returns account a's switches by module.
func (s *Service) Switches(ctx context.Context, a core.AccountID) (map[core.ModuleID]core.AccountModule, error) {
	list, err := s.st.Modules().ListAccountModules(ctx, a)
	if err != nil {
		return nil, fmt.Errorf("modules: switches of %s: %w", a, err)
	}
	out := make(map[core.ModuleID]core.AccountModule, len(list))
	for _, am := range list {
		out[am.ModuleID] = am
	}
	return out, nil
}

// SetEnabled switches module id on or off for account a, by actor from ip, and audits it. Switching on needs the
// module to be visible to a; otherwise, or for an unknown module, it is core.ErrNotFound. Switching off works for
// any module the registry has.
func (s *Service) SetEnabled(ctx context.Context, a core.AccountID, id core.ModuleID, on bool, actor core.PersonID,
	ip string) error {
	m, err := s.st.Modules().Get(ctx, id)
	if err != nil {
		return fmt.Errorf("modules: get %s: %w", id, err)
	}
	if on && !Visible(m, a) {
		return fmt.Errorf("modules: %s is not visible to the account: %w", id, core.ErrNotFound)
	}
	now := s.now()
	action := ActionDisable
	if on {
		action = ActionEnable
	}
	return s.st.Tx(ctx, func(ctx context.Context) error {
		am, err := s.st.Modules().GetAccountModule(ctx, a, id)
		if errors.Is(err, core.ErrNotFound) {
			am, err = core.AccountModule{AccountID: a, ModuleID: id}, nil
		}
		if err != nil {
			return fmt.Errorf("modules: switch of %s: %w", id, err)
		}
		am.Enabled, am.UpdatedAt = on, now
		if err := s.st.Modules().SetAccountModule(ctx, am); err != nil {
			return fmt.Errorf("modules: set the switch of %s: %w", id, err)
		}
		return s.st.Audit().Append(ctx, actorname.Stamp(ctx, s.st.People(), core.AuditEntry{At: now, AccountID: a,
			Actor: actor, Action: action, Target: string(id), IP: ip}))
	})
}

// SetConfigured records what module id said about account a's setup. A module the account never touched gets a
// switch row (off) once it reports the account configured, so that deleting the account reaches it. It runs in a store
// transaction, like every writer of the row: it reads, changes and writes the whole row, and a concurrent write (the
// owner's SetAccess) makes the transaction re-run on the new row instead of putting the old one back.
func (s *Service) SetConfigured(ctx context.Context, a core.AccountID, id core.ModuleID, configured bool) error {
	return s.st.Tx(ctx, func(ctx context.Context) error { return s.setConfigured(ctx, a, id, configured) })
}

// setConfigured is SetConfigured inside its transaction.
func (s *Service) setConfigured(ctx context.Context, a core.AccountID, id core.ModuleID, configured bool) error {
	am, err := s.st.Modules().GetAccountModule(ctx, a, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		if !configured {
			return nil
		}
		am = core.AccountModule{AccountID: a, ModuleID: id}
	case err != nil:
		return fmt.Errorf("modules: switch of %s: %w", id, err)
	case am.Configured == configured:
		return nil
	}
	am.Configured, am.UpdatedAt = configured, s.now()
	if err := s.st.Modules().SetAccountModule(ctx, am); err != nil {
		return fmt.Errorf("modules: set the switch of %s: %w", id, err)
	}
	return nil
}

// Touch makes sure account a has a switch row for module id (off unless it was on), so that deleting the account
// reaches the module: the hub calls it before the account's first setup reaches the module. It runs in a store
// transaction, so a row written concurrently (the owner's SetAccess) is never replaced by an empty one.
func (s *Service) Touch(ctx context.Context, a core.AccountID, id core.ModuleID) error {
	return s.st.Tx(ctx, func(ctx context.Context) error { return s.touch(ctx, a, id) })
}

// touch is Touch inside its transaction.
func (s *Service) touch(ctx context.Context, a core.AccountID, id core.ModuleID) error {
	_, err := s.st.Modules().GetAccountModule(ctx, a, id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("modules: switch of %s: %w", id, err)
	}
	if err := s.st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: a, ModuleID: id,
		UpdatedAt: s.now()}); err != nil {
		return fmt.Errorf("modules: set the switch of %s: %w", id, err)
	}
	return nil
}

// EnabledCounts returns, by module, how many accounts have it on and may (it is visible to them).
func (s *Service) EnabledCounts(ctx context.Context, mods []core.Module) (map[core.ModuleID]int, error) {
	accounts, err := s.st.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list accounts: %w", err)
	}
	byID := make(map[core.ModuleID]core.Module, len(mods))
	for _, m := range mods {
		byID[m.ID] = m
	}
	out := map[core.ModuleID]int{}
	for _, acc := range accounts {
		list, err := s.st.Modules().ListAccountModules(ctx, acc.ID)
		if err != nil {
			return nil, fmt.Errorf("modules: switches of %s: %w", acc.ID, err)
		}
		for _, am := range list {
			if m, ok := byID[am.ModuleID]; ok && am.Enabled && Visible(m, acc.ID) {
				out[am.ModuleID]++
			}
		}
	}
	return out, nil
}

// SetVisibility sets which accounts may switch module id on, by actor from ip. Every listed account must exist;
// with all set, the list is dropped.
func (s *Service) SetVisibility(ctx context.Context, id core.ModuleID, v core.Visibility, actor core.PersonID,
	ip string) (core.Module, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if v.All {
		v.Accounts = nil
	}
	seen := map[core.AccountID]bool{}
	accounts := []core.AccountID{}
	for _, a := range v.Accounts {
		if seen[a] {
			continue
		}
		seen[a] = true
		if _, err := s.st.Accounts().Get(ctx, a); errors.Is(err, core.ErrNotFound) {
			return core.Module{}, fmt.Errorf("modules: no account %q: %w", a, ErrInvalid)
		} else if err != nil {
			return core.Module{}, fmt.Errorf("modules: get account: %w", err)
		}
		accounts = append(accounts, a)
	}
	slices.Sort(accounts)
	v.Accounts = accounts
	now := s.now()
	var out core.Module
	defer s.recordsChanged()
	err := s.st.Tx(ctx, func(ctx context.Context) error {
		m, err := s.st.Modules().Get(ctx, id)
		if err != nil {
			return fmt.Errorf("modules: get %s: %w", id, err)
		}
		m.Visibility, m.UpdatedAt = v, now
		if err := s.st.Modules().Put(ctx, m); err != nil {
			return fmt.Errorf("modules: put %s: %w", id, err)
		}
		detail := map[string]string{"all": fmt.Sprint(v.All), "accounts": fmt.Sprint(len(v.Accounts))}
		out = m
		return s.st.Audit().Append(ctx, actorname.Stamp(ctx, s.st.People(), core.AuditEntry{At: now, Actor: actor,
			Action: ActionVisibility, Target: string(id), Detail: detail, IP: ip}))
	})
	return out, err
}

// --- the sync ---

// Sync copies the deployer's module records into the registry. Visibility and switches are kept; a module the
// deployer does not report any more is dropped and its grants are revoked.
func (s *Service) Sync(ctx context.Context) error {
	err := s.sync(ctx)
	if s.opts.OnSync != nil {
		s.opts.OnSync(err)
	}
	return err
}

func (s *Service) sync(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	infos, err := s.dep.Modules(ctx)
	if err != nil {
		return fmt.Errorf("modules: the deployer's modules: %w", err)
	}
	stored, err := s.st.Modules().List(ctx)
	if err != nil {
		return fmt.Errorf("modules: list: %w", err)
	}
	old := make(map[core.ModuleID]core.Module, len(stored))
	for _, m := range stored {
		old[m.ID] = m
	}
	now := s.now()
	seen := map[core.ModuleID]bool{}
	for _, info := range infos {
		id := core.ModuleID(info.ID)
		if !ValidID(id) {
			s.log.Warn("modules: the deployer reported a module with a bad id", zap.String("module", info.ID))
			continue
		}
		seen[id] = true
		s.warnLegacy(info)
		prev, had := old[id]
		m, err := fromInfo(info, prev, had, now)
		if err != nil {
			return err
		}
		if had && same(prev, m) {
			continue
		}
		// A new version never revokes anyone's grants: consent covers the module, and the admin vets its updates. The
		// admin log records the write tools it gained, so the gain is not silent.
		var added []string
		if had {
			added = newWriteTools(prev, info.Manifest)
		}
		notices, err := s.codeNotices(ctx, prev, had, m)
		if err != nil {
			return err
		}
		err = s.st.Tx(ctx, func(ctx context.Context) error {
			if err := s.st.Modules().Put(ctx, m); err != nil {
				return fmt.Errorf("modules: put %s: %w", id, err)
			}
			for _, e := range notices {
				if err := s.st.Audit().Append(ctx, e); err != nil {
					return fmt.Errorf("modules: audit the new code of %s: %w", id, err)
				}
			}
			return nil
		})
		s.recordsChanged()
		if err != nil {
			return err
		}
		if len(added) > 0 {
			s.log.Info("modules: a module gained write tools", zap.String("module", info.ID))
			if err := s.st.Audit().Append(ctx, core.AuditEntry{At: now, Action: ActionToolsAdded, Target: string(id),
				Detail: map[string]string{"tools": strings.Join(added, ",")}}); err != nil {
				s.log.Warn("modules: cannot audit", zap.Error(err))
			}
		}
	}
	for id := range old {
		if seen[id] {
			continue
		}
		if err := s.forget(ctx, id, now); err != nil {
			return err
		}
	}
	return nil
}

// warnLegacy logs once per module, while the hub runs, that its manifest still declares legacy_rest: the hub
// ignores it, so nothing is served for it (a version recorded by an earlier hub keeps the field until its next
// deploy). The sync calls it, under syncMu.
func (s *Service) warnLegacy(info deployapi.ModuleInfo) {
	if !info.Manifest.LegacyREST { //nolint:staticcheck // SA1019: the deprecated field is what this warns about
		return
	}
	id := core.ModuleID(info.ID)
	if s.legacy[id] {
		return
	}
	s.legacy[id] = true
	s.log.Warn("modules: the manifest declares legacy_rest, which the hub ignores: "+
		"nothing is served for it", zap.String("module", info.ID), zap.String("commit", info.Commit))
}

// codeNotices are the account entries for a module whose code changed: whoever runs code under a module
// id reads that module's data of every family, so each family whose data it may hold (an account with a switch row
// of it) is told in its own log when the module runs at a new commit, repo or path, or comes back after it vanished
// (a deploy over kept data). The owners read them; a member's view leaves them out (they are nobody's actions).
func (s *Service) codeNotices(ctx context.Context, prev core.Module, had bool, m core.Module) ([]core.AuditEntry,
	error) {
	if had && prev.Commit == m.Commit && prev.Repo == m.Repo && prev.Path == m.Path {
		return nil, nil
	}
	accounts, err := s.accountsWith(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	out := make([]core.AuditEntry, 0, len(accounts))
	for _, a := range accounts {
		detail := map[string]string{"repo": m.Repo, "path": m.Path, "commit": m.Commit, "version": m.Version}
		if m.Tag != "" {
			detail["tag"] = m.Tag
		}
		if had {
			detail["prev_commit"] = prev.Commit
			if prev.Repo != m.Repo || prev.Path != m.Path {
				detail["prev_repo"], detail["prev_path"] = prev.Repo, prev.Path
			}
		}
		out = append(out, core.AuditEntry{At: m.UpdatedAt, AccountID: a, Action: ActionDeploy, Target: string(m.ID),
			Detail: detail})
	}
	return out, nil
}

// forget drops a module the deployer no longer reports, revokes its grants and takes it out of every bundle choice;
// the record goes last, so a failure leaves it for the next sync to try again.
func (s *Service) forget(ctx context.Context, id core.ModuleID, now time.Time) error {
	if err := s.st.OAuth().RevokeGrantsByResource(ctx, id, now); err != nil {
		return fmt.Errorf("modules: revoke the grants of %s: %w", id, err)
	}
	if err := s.st.Bundles().DeleteModule(ctx, id); err != nil {
		return fmt.Errorf("modules: pull %s from the bundle choices: %w", id, err)
	}
	err := s.st.Modules().Delete(ctx, id)
	s.recordsChanged()
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("modules: delete %s: %w", id, err)
	}
	s.log.Info("modules: dropped a module the deployer no longer has", zap.String("module", string(id)))
	if err := s.st.Audit().Append(ctx, core.AuditEntry{At: now, Action: ActionVanished, Target: string(id)}); err != nil {
		s.log.Warn("modules: cannot audit", zap.Error(err))
	}
	return nil
}

// newWriteTools returns, sorted, the write tools of man that the stored module prev did not have as write tools
// (new ones, or read tools turned into write tools). A stored manifest that does not parse counts as having none.
func newWriteTools(prev core.Module, man contract.Manifest) []string {
	old := map[string]bool{}
	if pm, err := ManifestOf(prev); err == nil {
		for _, t := range pm.Tools {
			if t.Access != contract.AccessRead {
				old[t.Name] = true
			}
		}
	}
	var added []string
	for _, t := range man.Tools {
		if t.Access != contract.AccessRead && !old[t.Name] {
			added = append(added, t.Name)
		}
	}
	slices.Sort(added)
	return slices.Compact(added)
}

var knownStates = []core.ModuleState{core.ModuleDeploying, core.ModuleRunning, core.ModuleStopped, core.ModuleFailed}

// fromInfo is the registry record of a deployer record; prev is the record the hub had, if had.
func fromInfo(info deployapi.ModuleInfo, prev core.Module, had bool, now time.Time) (core.Module, error) {
	manifest, err := json.Marshal(info.Manifest)
	if err != nil {
		return core.Module{}, fmt.Errorf("modules: encode the manifest of %s: %w", info.ID, err)
	}
	state := core.ModuleState(info.State)
	if !slices.Contains(knownStates, state) {
		state = core.ModuleFailed
	}
	name := info.Manifest.Name
	if name == "" {
		name = info.ID
	}
	m := core.Module{
		ID: core.ModuleID(info.ID), Name: name, Repo: info.Repo, Path: info.Path, Commit: info.Commit, Tag: info.Tag,
		Version: info.Manifest.Version, Manifest: manifest, State: state, Upstream: info.Upstream,
		DeployedAt: info.Since, UpdatedAt: now,
	}
	if had {
		m.Visibility = prev.Visibility
		if prev.Commit == info.Commit && !prev.DeployedAt.IsZero() {
			m.DeployedAt = prev.DeployedAt
		}
	}
	if m.DeployedAt.IsZero() {
		m.DeployedAt = now
	}
	// The store keeps milliseconds; compare like with like, so an unchanged module is not written every minute.
	m.DeployedAt = time.UnixMilli(m.DeployedAt.UnixMilli()).UTC()
	return m, nil
}

// same reports whether two records differ only in UpdatedAt.
func same(a, b core.Module) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Repo == b.Repo && a.Path == b.Path && a.Commit == b.Commit &&
		a.Tag == b.Tag && a.Version == b.Version && bytes.Equal(a.Manifest, b.Manifest) && a.State == b.State &&
		a.Upstream == b.Upstream && a.DeployedAt.Equal(b.DeployedAt) && a.Visibility.All == b.Visibility.All &&
		slices.Equal(a.Visibility.Accounts, b.Visibility.Accounts)
}
