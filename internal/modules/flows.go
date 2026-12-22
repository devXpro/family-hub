package modules

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
)

// Bounds of what a flow accepts; the deployer checks the rest.
const (
	maxRepoLen    = 200
	maxRefLen     = 200
	maxSecrets    = 64
	maxSecretSize = 16 << 10
)

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	secretPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`) // §5.3
	reserved      = []string{"HUB_KEK", "HUB_DB_URL"}
)

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// checkText checks a required text field: not empty, at most limit bytes, no control characters.
func checkText(field, v string, limit int) error {
	switch {
	case v == "":
		return invalidf("%s is required", field)
	case len(v) > limit:
		return invalidf("%s is longer than %d bytes", field, limit)
	case !utf8.ValidString(v) || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return invalidf("%s holds control characters", field)
	}
	return nil
}

// checkRoot refuses a module path: a new plan or deploy always reads the repo's root, where the contract
// puts hub-module.yaml and the Dockerfile (docs/CONTRACT.md). A module deployed from a directory before keeps it for
// the versions the deployer recorded (start, rebuild, rollback); its next deploy comes from the root.
func checkRoot(p string) error {
	if p != "" {
		return invalidf("path must be empty: a module's hub-module.yaml and Dockerfile are at its repo's root")
	}
	return nil
}

// checkSecrets checks secret names (never values into errors or logs) and sizes.
func checkSecrets(values map[string]string) error {
	if len(values) > maxSecrets {
		return invalidf("at most %d secrets at once", maxSecrets)
	}
	for k, v := range values {
		if !secretPattern.MatchString(k) || slices.Contains(reserved, k) {
			return invalidf("%q is not a secret name a module may declare", k)
		}
		if len(v) > maxSecretSize {
			return invalidf("the value of %s is over %d bytes", k, maxSecretSize)
		}
	}
	return nil
}

func secretNames(values map[string]string) string {
	return strings.Join(slices.Sorted(maps.Keys(values)), ",")
}

func checkID(id core.ModuleID) error {
	if !ValidID(id) {
		return fmt.Errorf("modules: %q is not a module id: %w", id, core.ErrNotFound)
	}
	return nil
}

// Plan asks the deployer to resolve and check a module source. It can take minutes (a clone).
func (s *Service) Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	if err := checkText("repo", req.Repo, maxRepoLen); err != nil {
		return deployapi.PlanResponse{}, err
	}
	if err := checkText("ref", req.Ref, maxRefLen); err != nil {
		return deployapi.PlanResponse{}, err
	}
	if err := checkRoot(req.Path); err != nil {
		return deployapi.PlanResponse{}, err
	}
	out, err := s.dep.Plan(ctx, req)
	if err != nil {
		return deployapi.PlanResponse{}, fmt.Errorf("modules: plan: %w", err)
	}
	return out, nil
}

// Release says whether module id has an update: the deployer reads the module's repo, about once a minute
// unless refresh asks it again. A repo that cannot be read is the state unknown, not an error.
func (s *Service) Release(ctx context.Context, id core.ModuleID, refresh bool) (deployapi.Release, error) {
	if err := checkID(id); err != nil {
		return deployapi.Release{}, err
	}
	out, err := s.dep.Release(ctx, id, refresh)
	if err != nil {
		return deployapi.Release{}, fmt.Errorf("modules: the release of %s: %w", id, err)
	}
	return out, nil
}

// Deploy starts a deploy of module id at an exact commit, by actor from ip. With a release tag the deployer checks
// it against the commit and the manifest and records it; a commit the module runs already is refused there.
func (s *Service) Deploy(ctx context.Context, id core.ModuleID, req deployapi.DeployRequest, actor core.PersonID,
	ip string) (deployapi.Job, error) {
	if err := checkID(id); err != nil {
		return deployapi.Job{}, err
	}
	if err := checkText("repo", req.Repo, maxRepoLen); err != nil {
		return deployapi.Job{}, err
	}
	if !commitPattern.MatchString(req.Commit) {
		return deployapi.Job{}, invalidf("commit must be 40 lower-case hex characters")
	}
	if err := checkRoot(req.Path); err != nil {
		return deployapi.Job{}, err
	}
	if err := checkSecrets(req.Secrets); err != nil {
		return deployapi.Job{}, err
	}
	if req.Tag != "" { // the deployer checks the release tag itself
		if err := checkText("tag", req.Tag, maxRefLen); err != nil {
			return deployapi.Job{}, err
		}
	}
	detail := map[string]string{"repo": req.Repo, "commit": req.Commit}
	if req.Tag != "" {
		detail["tag"] = req.Tag
	}
	if len(req.Secrets) > 0 {
		detail["secrets"] = secretNames(req.Secrets)
	}
	return s.job(ctx, ActionDeploy, id, actor, ip, detail, func(ctx context.Context) (deployapi.Job, error) {
		return s.dep.Deploy(ctx, id, req)
	}, nil)
}

// Rollback starts a rollback of module id to its previous commit.
func (s *Service) Rollback(ctx context.Context, id core.ModuleID, actor core.PersonID, ip string) (deployapi.Job, error) {
	return s.simpleJob(ctx, ActionRollback, id, actor, ip, s.dep.Rollback)
}

// StartModule starts module id.
func (s *Service) StartModule(ctx context.Context, id core.ModuleID, actor core.PersonID, ip string) (deployapi.Job, error) {
	return s.simpleJob(ctx, ActionStart, id, actor, ip, s.dep.Start)
}

// StopModule stops module id.
func (s *Service) StopModule(ctx context.Context, id core.ModuleID, actor core.PersonID, ip string) (deployapi.Job, error) {
	return s.simpleJob(ctx, ActionStop, id, actor, ip, s.dep.Stop)
}

// Remove starts the removal of module id, keeping or wiping its data. Once the deployer accepted it, every grant of
// the module is revoked and the module is taken out of every person's bundle choice, so a module deployed later
// under the same id is in nobody's bundle until they tick it again. With keep the switch rows stay, so deleting an account fails closed until the module is
// back to erase it (people.ErrModuleGone). With wipe they go only once the job ended "succeeded":
// a failed wipe keeps them, audits module.remove.fail, and the families' deletions keep reaching the module.
//
// A wipe also works for an id that is not deployed any more but whose data was kept: the deployer starts a
// wipe-only job for it, or answers 404 when it kept nothing. On that 404 the switch rows go at once and Remove
// answers a Job without an ID; with no switch rows either it is core.ErrNotFound.
func (s *Service) Remove(ctx context.Context, id core.ModuleID, wipe bool, actor core.PersonID, ip string) (deployapi.Job, error) {
	if err := checkID(id); err != nil {
		return deployapi.Job{}, err
	}
	data := "keep"
	var onEnd func(context.Context, deployapi.Job)
	if wipe {
		data = "wipe"
		onEnd = func(ctx context.Context, j deployapi.Job) { s.finishWipe(ctx, id, j) }
	}
	var nothingKept bool
	j, err := s.job(ctx, ActionRemove, id, actor, ip, map[string]string{"data": data},
		func(ctx context.Context) (deployapi.Job, error) {
			j, err := s.dep.Remove(ctx, id, wipe)
			if err != nil {
				nothingKept = wipe && j.ID == "" && errors.Is(err, core.ErrNotFound)
				return j, err
			}
			if err := s.st.OAuth().RevokeGrantsByResource(ctx, id, s.now()); err != nil {
				return j, fmt.Errorf("modules: the removal of %s started, but revoking its grants failed: %w", id, err)
			}
			if err := s.st.Bundles().DeleteModule(ctx, id); err != nil {
				return j, fmt.Errorf("modules: the removal of %s started, but pulling it from the bundles failed: %w",
					id, err)
			}
			return j, nil
		}, onEnd)
	if nothingKept {
		return deployapi.Job{}, s.dropKept(context.WithoutCancel(ctx), id, actor, ip, err)
	}
	return j, err
}

// dropKept deletes the switch rows of module id, of which the deployer kept nothing (it answered notFound to a
// wipe): nothing of the accounts is left there to erase, so their deletions must not wait for it. With no rows
// either, notFound is the answer.
func (s *Service) dropKept(ctx context.Context, id core.ModuleID, actor core.PersonID, ip string, notFound error) error {
	accounts, err := s.accountsWith(ctx, id)
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		return fmt.Errorf("modules: remove %s: %w", id, notFound)
	}
	// Audited first: the rows are the families' only link to a module's data, and they never go unrecorded.
	s.audit(ctx, core.AuditEntry{At: s.now(), Actor: actor, Action: ActionRemove, Target: string(id), IP: ip,
		Detail: map[string]string{"data": "wipe", "job": "", "kept": "none", "accounts": fmt.Sprint(len(accounts))}})
	if err := s.st.OAuth().RevokeGrantsByResource(ctx, id, s.now()); err != nil {
		return fmt.Errorf("modules: revoke the grants of %s: %w", id, err)
	}
	return s.deleteSwitches(ctx, id)
}

// finishWipe is the end of a watched removal with wipe: on success every account's switch row of module id
// goes and module.remove.done is audited; on failure the rows stay and module.remove.fail is audited. Both entries
// end the wipe for the restart scan (resumeWipes).
func (s *Service) finishWipe(ctx context.Context, id core.ModuleID, j deployapi.Job) {
	detail := map[string]string{"job": j.ID}
	switch j.State {
	case deployapi.JobSucceeded:
		if err := s.deleteSwitches(ctx, id); err != nil {
			// No done entry: the next start of the hub finds the wipe pending and tries again.
			s.log.Error("modules: a wipe succeeded, but its switch rows were not deleted", zap.String("module",
				string(id)), zap.String("job", j.ID), zap.Error(err))
			return
		}
		s.log.Info("modules: a wipe succeeded; the module's switch rows are gone", zap.String("module", string(id)))
		s.audit(ctx, core.AuditEntry{At: s.now(), Action: ActionRemoveDone, Target: string(id), Detail: detail})
	case deployapi.JobFailed:
		for _, st := range j.Steps {
			if st.State == deployapi.JobFailed {
				detail["step"] = st.Name
				break
			}
		}
		s.log.Warn("modules: a wipe failed; the module's switch rows stay", zap.String("module", string(id)),
			zap.String("job", j.ID))
		s.audit(ctx, core.AuditEntry{At: s.now(), Action: ActionRemoveFail, Target: string(id), Detail: detail})
	}
}

// deleteSwitches deletes every account's switch row of module id, whose data is gone: nothing of the accounts is
// left there to erase, and nobody is connected to it any more (its person setups, tab pins, its place in the bundle
// choices, tunnel rows and worker limits go too).
func (s *Service) deleteSwitches(ctx context.Context, id core.ModuleID) error {
	if err := s.st.PersonSetups().DeleteModule(ctx, id); err != nil {
		return fmt.Errorf("modules: delete the person setups of %s: %w", id, err)
	}
	if err := s.st.TabPins().DeleteModule(ctx, id); err != nil {
		return fmt.Errorf("modules: delete the tab pins of %s: %w", id, err)
	}
	if err := s.st.Bundles().DeleteModule(ctx, id); err != nil {
		return fmt.Errorf("modules: pull %s from the bundle choices: %w", id, err)
	}
	if err := s.st.Tunnels().DeleteModule(ctx, id); err != nil { // its rows in the tunnels go too
		return fmt.Errorf("modules: delete the tunnel rows of %s: %w", id, err)
	}
	if s.drainer != nil { // and its workers' limits
		if err := s.drainer.Forget(ctx, id); err != nil {
			return fmt.Errorf("modules: delete the worker limits of %s: %w", id, err)
		}
	}
	accounts, err := s.st.Accounts().List(ctx)
	if err != nil {
		return fmt.Errorf("modules: list accounts: %w", err)
	}
	for _, acc := range accounts {
		if err := s.st.Modules().DeleteAccountModule(ctx, acc.ID, id); err != nil {
			return fmt.Errorf("modules: delete the switch of %s: %w", id, err)
		}
	}
	return nil
}

// accountsWith returns, sorted, the accounts that have a switch row of module id: the families whose data the
// module may hold, the ones that deleting everything reaches.
func (s *Service) accountsWith(ctx context.Context, id core.ModuleID) ([]core.AccountID, error) {
	accounts, err := s.st.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list accounts: %w", err)
	}
	var out []core.AccountID
	for _, acc := range accounts {
		_, err := s.st.Modules().GetAccountModule(ctx, acc.ID, id)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("modules: switch of %s: %w", id, err)
		}
		out = append(out, acc.ID)
	}
	slices.Sort(out)
	return out, nil
}

// KeptModule is a module id the registry does not have but some accounts still have switch rows of: it was removed
// with its data kept (or vanished from the deployer), and those families cannot delete everything until the
// superadmin wipes it or deploys it again.
type KeptModule struct {
	ID       core.ModuleID
	Accounts int // how many accounts have a switch row of it
}

// Kept returns the kept modules, sorted by id.
func (s *Service) Kept(ctx context.Context) ([]KeptModule, error) {
	mods, err := s.st.Modules().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list: %w", err)
	}
	deployed := make(map[core.ModuleID]bool, len(mods))
	for _, m := range mods {
		deployed[m.ID] = true
	}
	accounts, err := s.st.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: list accounts: %w", err)
	}
	counts := map[core.ModuleID]int{}
	for _, acc := range accounts {
		list, err := s.st.Modules().ListAccountModules(ctx, acc.ID)
		if err != nil {
			return nil, fmt.Errorf("modules: switches of %s: %w", acc.ID, err)
		}
		for _, am := range list {
			if !deployed[am.ModuleID] {
				counts[am.ModuleID]++
			}
		}
	}
	out := make([]KeptModule, 0, len(counts))
	for _, id := range slices.Sorted(maps.Keys(counts)) {
		out = append(out, KeptModule{ID: id, Accounts: counts[id]})
	}
	return out, nil
}

// How far back resumeWipes looks: the deployer keeps a job for 30 days, so an older wipe cannot be asked about.
const (
	wipeLookback  = 30 * 24 * time.Hour
	wipeScanPage  = 200
	wipeScanLimit = 100000
)

// resumeWipes finds the wipes a previous run of the hub started and did not see to their end (durably across a
// restart) and watches them again. Per module, the newest of its module.remove, module.remove.done,
// module.remove.fail and module.deploy system entries decides: a module.remove with data=wipe and a job is pending.
func (s *Service) resumeWipes(ctx context.Context) error {
	cutoff := s.now().Add(-wipeLookback)
	decided := map[core.ModuleID]bool{}
	pending := map[core.ModuleID]string{}
	before := ""
scan:
	for scanned := 0; scanned < wipeScanLimit; {
		batch, err := s.st.Audit().ListSystem(ctx, before, wipeScanPage)
		if err != nil {
			return fmt.Errorf("modules: read the system audit: %w", err)
		}
		for _, e := range batch {
			if e.At.Before(cutoff) {
				break scan
			}
			id := core.ModuleID(e.Target)
			if decided[id] {
				continue
			}
			switch e.Action {
			case ActionRemove:
				decided[id] = true
				if e.Detail["data"] == "wipe" && e.Detail["job"] != "" {
					pending[id] = e.Detail["job"]
				}
			case ActionRemoveDone, ActionRemoveFail, ActionDeploy:
				decided[id] = true
			}
		}
		if len(batch) < wipeScanPage {
			break
		}
		scanned += len(batch)
		before = batch[len(batch)-1].ID
	}
	for _, id := range slices.Sorted(maps.Keys(pending)) {
		s.log.Info("modules: resuming a wipe a previous run started", zap.String("module", string(id)),
			zap.String("job", pending[id]))
		s.watch(deployapi.Job{ID: pending[id], Module: string(id), State: deployapi.JobQueued},
			func(ctx context.Context, j deployapi.Job) { s.finishWipe(ctx, id, j) })
	}
	return nil
}

// SetSecrets sets or replaces secrets of module id. Only the names are audited.
func (s *Service) SetSecrets(ctx context.Context, id core.ModuleID, values map[string]string, actor core.PersonID,
	ip string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if len(values) == 0 {
		return invalidf("values must name at least one secret")
	}
	if err := checkSecrets(values); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.dep.SetSecrets(ctx, id, values); err != nil {
		return fmt.Errorf("modules: set the secrets of %s: %w", id, err)
	}
	s.audit(ctx, core.AuditEntry{At: s.now(), Actor: actor, Action: ActionSecrets, Target: string(id), IP: ip,
		Detail: map[string]string{"names": secretNames(values)}})
	return nil
}

// Job returns a deployer job. A finished one queues a sync, so the registry catches up with what it did.
func (s *Service) Job(ctx context.Context, id string) (deployapi.Job, error) {
	if err := checkText("job", id, 128); err != nil {
		return deployapi.Job{}, fmt.Errorf("modules: bad job id: %w", core.ErrNotFound)
	}
	j, err := s.dep.Job(ctx, id)
	if err != nil {
		return deployapi.Job{}, fmt.Errorf("modules: job: %w", err)
	}
	if finished(j) {
		s.Kick()
	}
	return j, nil
}

// Allowlist returns the deployer's repo patterns.
func (s *Service) Allowlist(ctx context.Context) ([]string, error) {
	p, err := s.dep.Allowlist(ctx)
	if err != nil {
		return nil, fmt.Errorf("modules: allowlist: %w", err)
	}
	return p, nil
}

func (s *Service) simpleJob(ctx context.Context, action string, id core.ModuleID, actor core.PersonID, ip string,
	start func(context.Context, core.ModuleID) (deployapi.Job, error)) (deployapi.Job, error) {
	if err := checkID(id); err != nil {
		return deployapi.Job{}, err
	}
	return s.job(ctx, action, id, actor, ip, nil, func(ctx context.Context) (deployapi.Job, error) {
		return start(ctx, id)
	}, nil)
}

// job starts a deployer job, audits it and watches it to the end, then runs onEnd (when set) with the finished job.
// The start runs on a context the client cannot cancel: once the deployer took the job, the hub must audit and
// watch it.
func (s *Service) job(ctx context.Context, action string, id core.ModuleID, actor core.PersonID, ip string,
	detail map[string]string, start func(context.Context) (deployapi.Job, error),
	onEnd func(context.Context, deployapi.Job)) (deployapi.Job, error) {
	ctx = context.WithoutCancel(ctx)
	drained := s.drain(ctx, action, id) // the module's workers go first (drain.go)
	j, err := start(ctx)
	if err != nil && j.ID == "" {
		drained()
		return deployapi.Job{}, fmt.Errorf("modules: %s %s: %w", action, id, err)
	}
	if detail == nil {
		detail = map[string]string{}
	}
	detail["job"] = j.ID
	s.audit(ctx, core.AuditEntry{At: s.now(), Actor: actor, Action: action, Target: string(id), Detail: detail, IP: ip})
	s.watch(j, onEnd, drained)
	if err != nil {
		return deployapi.Job{}, err
	}
	return j, nil
}

// audit appends e with the actor's name stamped on it (internal/admin/actorname).
func (s *Service) audit(ctx context.Context, e core.AuditEntry) {
	e = actorname.Stamp(ctx, s.st.People(), e)
	if err := s.st.Audit().Append(ctx, e); err != nil {
		s.log.Error("modules: cannot audit", zap.String("action", e.Action), zap.Error(err))
	}
}

func finished(j deployapi.Job) bool {
	return j.State == deployapi.JobSucceeded || j.State == deployapi.JobFailed
}

// watch syncs now, then polls job j until it ends, runs onEnd (when set) with the finished job and syncs again. A
// job that does not end within JobTimeout, or that the deployer no longer knows, is left: onEnd never runs for it.
// after runs once the watch is over, however it ended.
func (s *Service) watch(j deployapi.Job, onEnd func(context.Context, deployapi.Job), after ...func()) {
	s.Kick()
	if finished(j) && onEnd == nil {
		for _, fn := range after {
			fn()
		}
		return
	}
	s.goBackground(func(ctx context.Context) {
		defer func() {
			for _, fn := range after {
				fn()
			}
		}()
		end, ok := j, finished(j)
		if !ok {
			end, ok = s.poll(ctx, j.ID)
		}
		if ok {
			if onEnd != nil {
				onEnd(ctx, end)
			}
			s.syncLogged(ctx)
		}
		if s.opts.OnJobEnd != nil {
			s.opts.OnJobEnd(end)
		}
	})
}

// poll asks for job id every PollEvery until it ends (true), or until JobTimeout, the deployer forgetting it, or
// the service stopping (false).
func (s *Service) poll(ctx context.Context, id string) (deployapi.Job, bool) {
	deadline := time.NewTimer(s.opts.JobTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(s.opts.PollEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return deployapi.Job{ID: id}, false
		case <-deadline.C:
			s.log.Warn("modules: stopped watching a job that did not end", zap.String("job", id))
			s.syncLogged(ctx)
			return deployapi.Job{ID: id}, false
		case <-tick.C:
		}
		cur, err := s.dep.Job(ctx, id)
		if errors.Is(err, core.ErrNotFound) {
			s.log.Warn("modules: the deployer no longer knows a watched job", zap.String("job", id))
			return deployapi.Job{ID: id}, false
		}
		if err != nil {
			s.log.Warn("modules: cannot poll a job", zap.String("job", id), zap.Error(err))
			continue
		}
		if finished(cur) {
			return cur, true
		}
	}
}
