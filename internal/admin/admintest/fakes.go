package admintest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Deployer is a fake core.Deployer. Tests set Infos (what Modules answers), PlanAnswer, Releases (by module),
// Patterns and Errs (by method name: "Modules", "Plan", "Deploy", …); every job it starts is queued until Finish.
type Deployer struct {
	mu         sync.Mutex
	Infos      map[core.ModuleID]deployapi.ModuleInfo
	PlanAnswer deployapi.PlanResponse
	Releases   map[core.ModuleID]deployapi.Release
	Patterns   []string
	Errs       map[string]error
	jobs       map[string]deployapi.Job
	calls      []string
	secrets    map[core.ModuleID]map[string]string
	seq        int
}

// NewDeployer returns an empty Deployer.
func NewDeployer() *Deployer {
	return &Deployer{Infos: map[core.ModuleID]deployapi.ModuleInfo{}, Releases: map[core.ModuleID]deployapi.Release{},
		Errs: map[string]error{}, jobs: map[string]deployapi.Job{}, secrets: map[core.ModuleID]map[string]string{}}
}

// SetRelease sets what Release answers for a module.
func (d *Deployer) SetRelease(r deployapi.Release) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Releases[core.ModuleID(r.Module)] = r
}

var _ core.Deployer = (*Deployer)(nil)

// SetInfo puts a module record, as the deployer would after a deploy.
func (d *Deployer) SetInfo(info deployapi.ModuleInfo) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.Infos[core.ModuleID(info.ID)] = info
}

// DropInfo removes a module record.
func (d *Deployer) DropInfo(id core.ModuleID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.Infos, id)
}

// SetErr makes method fail with err; nil clears it.
func (d *Deployer) SetErr(method string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err == nil {
		delete(d.Errs, method)
		return
	}
	d.Errs[method] = err
}

// Calls returns the calls so far, e.g. "Deploy school", "Remove school wipe".
func (d *Deployer) Calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

// Secrets returns the secrets set for a module by Deploy and SetSecrets.
func (d *Deployer) Secrets(id core.ModuleID) map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return maps.Clone(d.secrets[id])
}

// Finish ends a job in state (deployapi.JobSucceeded or JobFailed).
func (d *Deployer) Finish(id, state string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	j := d.jobs[id]
	j.State, j.FinishedAt = state, time.Now().UTC()
	d.jobs[id] = j
}

func (d *Deployer) begin(method string, id core.ModuleID, detail string) (deployapi.Job, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, method+" "+string(id)+detail)
	if err := d.Errs[method]; err != nil {
		return deployapi.Job{}, err
	}
	d.seq++
	kinds := map[string]string{"Deploy": deployapi.JobDeploy, "Rollback": deployapi.JobRollback,
		"Start": deployapi.JobStart, "Stop": deployapi.JobStop, "Remove": deployapi.JobRemove}
	j := deployapi.Job{ID: fmt.Sprintf("job_%d", d.seq), Module: string(id), Kind: kinds[method],
		State: deployapi.JobQueued, Steps: []deployapi.Step{{Name: "run", State: deployapi.JobQueued}},
		StartedAt: time.Now().UTC()}
	d.jobs[j.ID] = j
	return j, nil
}

func (d *Deployer) simple(method string) error { return d.simpleAs(method, method) }

// simpleAs records label as the call and answers the error set for method.
func (d *Deployer) simpleAs(method, label string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, label)
	return d.Errs[method]
}

// Modules implements core.Deployer.
func (d *Deployer) Modules(context.Context) ([]deployapi.ModuleInfo, error) {
	if err := d.simple("Modules"); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := slices.Collect(maps.Values(d.Infos))
	slices.SortFunc(out, func(x, y deployapi.ModuleInfo) int {
		if x.ID < y.ID {
			return -1
		}
		return 1
	})
	return out, nil
}

// Module implements core.Deployer.
func (d *Deployer) Module(_ context.Context, id core.ModuleID) (deployapi.ModuleInfo, error) {
	if err := d.simple("Module"); err != nil {
		return deployapi.ModuleInfo{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	info, ok := d.Infos[id]
	if !ok {
		return deployapi.ModuleInfo{}, notFound("deployer module")
	}
	return info, nil
}

// Release implements core.Deployer: what SetRelease set, for a module the deployer has; notFound otherwise.
func (d *Deployer) Release(_ context.Context, id core.ModuleID, refresh bool) (deployapi.Release, error) {
	if err := d.simpleAs("Release", fmt.Sprintf("Release %s refresh=%t", id, refresh)); err != nil {
		return deployapi.Release{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.Infos[id]; !ok {
		return deployapi.Release{}, notFound("deployer module")
	}
	r, ok := d.Releases[id]
	if !ok {
		return deployapi.Release{Module: string(id), State: deployapi.ReleaseUnknown, Message: "not set"}, nil
	}
	return r, nil
}

// Plan implements core.Deployer.
func (d *Deployer) Plan(_ context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	if err := d.simpleAs("Plan", "Plan "+req.Repo+"@"+req.Ref+":"+req.Path); err != nil {
		return deployapi.PlanResponse{}, err
	}
	return d.PlanAnswer, nil
}

// Deploy implements core.Deployer.
func (d *Deployer) Deploy(_ context.Context, id core.ModuleID, req deployapi.DeployRequest) (deployapi.Job, error) {
	detail := " " + req.Repo + "@" + req.Commit
	if req.Tag != "" {
		detail += " " + req.Tag
	}
	j, err := d.begin("Deploy", id, detail)
	if err == nil && len(req.Secrets) > 0 {
		d.mu.Lock()
		d.secrets[id] = maps.Clone(req.Secrets)
		d.mu.Unlock()
	}
	return j, err
}

// Rollback implements core.Deployer.
func (d *Deployer) Rollback(_ context.Context, id core.ModuleID) (deployapi.Job, error) {
	return d.begin("Rollback", id, "")
}

// Start implements core.Deployer.
func (d *Deployer) Start(_ context.Context, id core.ModuleID) (deployapi.Job, error) {
	return d.begin("Start", id, "")
}

// Stop implements core.Deployer.
func (d *Deployer) Stop(_ context.Context, id core.ModuleID) (deployapi.Job, error) {
	return d.begin("Stop", id, "")
}

// Remove implements core.Deployer.
func (d *Deployer) Remove(_ context.Context, id core.ModuleID, wipeData bool) (deployapi.Job, error) {
	data := " keep"
	if wipeData {
		data = " wipe"
	}
	return d.begin("Remove", id, data)
}

// SetSecrets implements core.Deployer.
func (d *Deployer) SetSecrets(_ context.Context, id core.ModuleID, values map[string]string) error {
	if err := d.simpleAs("SetSecrets", "SetSecrets "+string(id)); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.secrets[id] = maps.Clone(values)
	return nil
}

// Job implements core.Deployer.
func (d *Deployer) Job(_ context.Context, id string) (deployapi.Job, error) {
	if err := d.simple("Job"); err != nil {
		return deployapi.Job{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	j, ok := d.jobs[id]
	if !ok {
		return deployapi.Job{}, notFound("job")
	}
	return j, nil
}

// Allowlist implements core.Deployer.
func (d *Deployer) Allowlist(context.Context) ([]string, error) {
	if err := d.simple("Allowlist"); err != nil {
		return nil, err
	}
	return slices.Clone(d.Patterns), nil
}

// Call is one call the Caller got. Account is the account the call was made for.
type Call struct {
	Method  string // "Status", "HubStatus", "GetSetup", "PutSetup", "DeleteAccount", "DeletePerson"
	Module  core.ModuleID
	Account core.AccountID
	Person  core.PersonID // the viewer, the actor of DeleteAccount, or the person of DeletePerson
	Values  map[string]string
}

// Caller is a fake core.ModuleCaller. A module's answers come from Statuses and Setups (by module, then account);
// PersonSetups (by module, then person) take precedence over Setups for a person-scoped module's setup. Errs fails a
// method for a module (key "PutSetup school").
type Caller struct {
	mu           sync.Mutex
	Statuses     map[core.ModuleID]map[core.AccountID]contract.Status
	Setups       map[core.ModuleID]map[core.AccountID]contract.SetupState
	PersonSetups map[core.ModuleID]map[core.PersonID]contract.SetupState
	Errs         map[string]error
	calls        []Call
	// Block, when set, is received from before DeleteAccount answers; Waiting, when set, gets a value as a call
	// starts to wait on Block.
	Block   chan struct{}
	Waiting chan struct{}
}

// NewCaller returns an empty Caller.
func NewCaller() *Caller {
	return &Caller{Statuses: map[core.ModuleID]map[core.AccountID]contract.Status{},
		Setups:       map[core.ModuleID]map[core.AccountID]contract.SetupState{},
		PersonSetups: map[core.ModuleID]map[core.PersonID]contract.SetupState{}, Errs: map[string]error{}}
}

var _ core.ModuleCaller = (*Caller)(nil)

// SetErr makes method fail for module m; nil clears it.
func (c *Caller) SetErr(method string, m core.ModuleID, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := method + " " + string(m)
	if err == nil {
		delete(c.Errs, key)
		return
	}
	c.Errs[key] = err
}

// SetStatus sets what Status answers for (m, a).
func (c *Caller) SetStatus(m core.ModuleID, a core.AccountID, s contract.Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Statuses[m] == nil {
		c.Statuses[m] = map[core.AccountID]contract.Status{}
	}
	c.Statuses[m][a] = s
}

// SetSetup sets what GetSetup and PutSetup answer for (m, a).
func (c *Caller) SetSetup(m core.ModuleID, a core.AccountID, s contract.SetupState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Setups[m] == nil {
		c.Setups[m] = map[core.AccountID]contract.SetupState{}
	}
	c.Setups[m][a] = s
}

// SetPersonSetup sets what GetSetup and PutSetup answer for person p at m, whatever the account.
func (c *Caller) SetPersonSetup(m core.ModuleID, p core.PersonID, s contract.SetupState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.PersonSetups[m] == nil {
		c.PersonSetups[m] = map[core.PersonID]contract.SetupState{}
	}
	c.PersonSetups[m][p] = s
}

// setup is the answer of GetSetup and PutSetup for the viewer v at m. The caller holds mu.
func (c *Caller) setup(m core.ModuleID, v core.Viewer) contract.SetupState {
	if s, ok := c.PersonSetups[m][v.Person.ID]; ok {
		return s
	}
	return c.Setups[m][v.Account.ID]
}

// Calls returns the calls so far.
func (c *Caller) Calls() []Call {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

func (c *Caller) record(call Call) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
	return c.Errs[call.Method+" "+string(call.Module)]
}

// Status implements core.ModuleCaller.
func (c *Caller) Status(_ context.Context, m core.ModuleID, v core.Viewer) (contract.Status, error) {
	if err := c.record(Call{Method: "Status", Module: m, Account: v.Account.ID, Person: v.Person.ID}); err != nil {
		return contract.Status{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Statuses[m][v.Account.ID], nil
}

// HubStatus implements core.ModuleCaller. Unlike the real one it answers the detail set with SetStatus, so a test
// can prove that its user drops it too. The call's Person is the owner.
func (c *Caller) HubStatus(_ context.Context, m core.ModuleID, a core.AccountID, owner core.PersonID) (contract.Status,
	error) {
	if err := c.record(Call{Method: "HubStatus", Module: m, Account: a, Person: owner}); err != nil {
		return contract.Status{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Statuses[m][a], nil
}

// GetSetup implements core.ModuleCaller.
func (c *Caller) GetSetup(_ context.Context, m core.ModuleID, v core.Viewer) (contract.SetupState, error) {
	if err := c.record(Call{Method: "GetSetup", Module: m, Account: v.Account.ID, Person: v.Person.ID}); err != nil {
		return contract.SetupState{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setup(m, v), nil
}

// PutSetup implements core.ModuleCaller.
func (c *Caller) PutSetup(_ context.Context, m core.ModuleID, v core.Viewer,
	values map[string]string) (contract.SetupState, error) {
	if err := c.record(Call{Method: "PutSetup", Module: m, Account: v.Account.ID, Person: v.Person.ID,
		Values: maps.Clone(values)}); err != nil {
		return contract.SetupState{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setup(m, v), nil
}

// DeleteAccount implements core.ModuleCaller.
func (c *Caller) DeleteAccount(ctx context.Context, m core.ModuleID, a core.AccountID, actor core.PersonID) error {
	if c.Block != nil {
		if c.Waiting != nil {
			c.Waiting <- struct{}{}
		}
		select {
		case <-c.Block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.record(Call{Method: "DeleteAccount", Module: m, Account: a, Person: actor})
}

// DeletePerson implements core.ModuleCaller.
func (c *Caller) DeletePerson(_ context.Context, m core.ModuleID, a core.AccountID, p core.PersonID) error {
	return c.record(Call{Method: "DeletePerson", Module: m, Account: a, Person: p})
}

// Revoker is a fake of the OAuth grant revoker ((*oauth.Server).RevokeGrant): it revokes in the store and audits
// oauth.grant.revoke as the real one does.
type Revoker struct {
	Store *Store
	mu    sync.Mutex
	calls []core.GrantID
}

// RevokeGrant revokes grant id.
func (r *Revoker) RevokeGrant(ctx context.Context, id core.GrantID, actor core.PersonID, ip string) error {
	r.mu.Lock()
	r.calls = append(r.calls, id)
	r.mu.Unlock()
	g, err := r.Store.OAuth().GetGrant(ctx, id)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := r.Store.OAuth().RevokeGrant(ctx, id, now); err != nil {
		return err
	}
	return r.Store.Audit().Append(ctx, core.AuditEntry{At: now, AccountID: g.AccountID, Actor: actor,
		Action: "oauth.grant.revoke", Target: string(id), IP: ip})
}

// Calls returns the grants revoked so far.
func (r *Revoker) Calls() []core.GrantID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}
