package admin

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
)

type confirmBody struct {
	Confirm string `json:"confirm"`
}

type visibilityJSON struct {
	All      bool             `json:"all"`
	Accounts []core.AccountID `json:"accounts"`
}

type adminModuleJSON struct {
	ID         core.ModuleID    `json:"id"`
	Name       string           `json:"name"`
	Version    string           `json:"version"`
	Repo       string           `json:"repo"`
	Path       string           `json:"path"`
	Commit     string           `json:"commit"`
	Tag        string           `json:"tag,omitempty"` // the release tag the running version was deployed by
	State      core.ModuleState `json:"state"`
	DeployedAt string           `json:"deployed_at"`
	Visibility visibilityJSON   `json:"visibility"`
	EnabledIn  int              `json:"enabled_in"` // how many accounts have it on
	Secrets    []string         `json:"secrets"`    // the names the manifest declares, never the values
	// Workers is whether the manifest declares workers: only then do the apps ask for the module's sessions
	// (GET /api/admin/modules/{id}/workers, a 404 for any other module).
	Workers bool `json:"workers"`
	// Title is the manifest's tab title per language: the module's name as the person reads it in the tab, which the
	// admin pages show instead of Name. Absent for a module without a tab.
	Title map[string]string `json:"title,omitempty"`
}

func adminModuleOf(m core.Module, enabledIn int) adminModuleJSON {
	accounts := m.Visibility.Accounts
	if accounts == nil {
		accounts = []core.AccountID{}
	}
	man, _ := modules.ManifestOf(m) // a broken manifest declares no secrets
	secrets := man.Secrets
	if secrets == nil {
		secrets = []string{}
	}
	var title map[string]string
	if man.Tab != nil {
		title = man.Tab.Title
	}
	return adminModuleJSON{ID: m.ID, Name: m.Name, Version: m.Version, Repo: m.Repo, Path: m.Path, Commit: m.Commit,
		Tag: m.Tag, State: m.State, DeployedAt: rfc3339(m.DeployedAt),
		Visibility: visibilityJSON{All: m.Visibility.All, Accounts: accounts}, EnabledIn: enabledIn, Secrets: secrets,
		Workers: len(man.Workers) > 0, Title: title}
}

// listModules is GET /api/admin/modules: the registry. A module whose first deploy failed is not in it (the
// deployer keeps no record); its job tells what happened.
func (h *Handler) listModules(c *gin.Context) {
	ctx := c.Request.Context()
	mods, err := h.Modules.List(ctx)
	if err != nil {
		h.fail(c, err)
		return
	}
	counts, err := h.Modules.EnabledCounts(ctx, mods)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := make([]adminModuleJSON, 0, len(mods))
	for _, m := range mods {
		out = append(out, adminModuleOf(m, counts[m.ID]))
	}
	c.JSON(http.StatusOK, out)
}

// release is GET /api/admin/modules/{id}/release[?refresh=1]: whether the module has an update, as the
// deployer reads its repo (deployapi.Release; cached there for about a minute, refresh reads again). A repo that
// cannot be read is 200 with the state unknown; an unknown module is 404.
func (h *Handler) release(c *gin.Context) {
	var refresh bool
	switch c.Query("refresh") {
	case "":
	case "1":
		refresh = true
	default:
		h.fail(c, invalid("refresh must be 1 or absent"))
		return
	}
	out, err := h.Modules.Release(c.Request.Context(), core.ModuleID(c.Param("id")), refresh)
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// plan is POST /api/admin/modules/plan: the deployer clones and checks; that can take minutes, and the call waits
// as long as the client does (the deployer client caps it at 6 minutes).
func (h *Handler) plan(c *gin.Context) {
	var body deployapi.PlanRequest
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	out, err := h.Modules.Plan(c.Request.Context(), body)
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	if out.Problems == nil {
		out.Problems = []deployapi.Problem{}
	}
	c.JSON(http.StatusOK, out)
}

// deploy is POST /api/admin/modules/{id}/deploy (step-up) → the job. Secret values go to the deployer only.
func (h *Handler) deploy(c *gin.Context) {
	var body deployapi.DeployRequest
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	v := viewer(c)
	j, err := h.Modules.Deploy(c.Request.Context(), core.ModuleID(c.Param("id")), body, v.Person.ID, h.ip(c))
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	c.JSON(http.StatusOK, j)
}

// simpleJob serves rollback, start and stop (step-up) → the job.
func (h *Handler) simpleJob(start func(context.Context, core.ModuleID, core.PersonID, string) (deployapi.Job,
	error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		j, err := start(c.Request.Context(), core.ModuleID(c.Param("id")), viewer(c).Person.ID, h.ip(c))
		if err != nil {
			h.failDeployer(c, err)
			return
		}
		c.JSON(http.StatusOK, j)
	}
}

// removeModule is DELETE /api/admin/modules/{id}?data=keep|wipe (step-up) → the job. data is required.
//
// A wipe of an id the registry does not have is the way out for kept data: it erases that module's data of
// every family, so the body must confirm the id, {"confirm": id}. The deployer then wipes what it kept (the job), or
// kept nothing: then the families' switch rows go at once and the answer is 204.
func (h *Handler) removeModule(c *gin.Context) {
	var wipe bool
	switch c.Query("data") {
	case "keep":
	case "wipe":
		wipe = true
	default:
		h.fail(c, invalid("data must be keep or wipe"))
		return
	}
	ctx, id := c.Request.Context(), core.ModuleID(c.Param("id"))
	if wipe {
		_, err := h.Store.Modules().Get(ctx, id)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			h.fail(c, err)
			return
		}
		if err != nil {
			var body confirmBody
			if err := decode(c, &body); err != nil {
				h.fail(c, err)
				return
			}
			if body.Confirm != string(id) {
				h.fail(c, invalid("the module is not deployed: to erase its kept data, confirm must equal its id"))
				return
			}
		}
	}
	j, err := h.Modules.Remove(ctx, id, wipe, viewer(c).Person.ID, h.ip(c))
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	if j.ID == "" {
		noContent(c)
		return
	}
	c.JSON(http.StatusOK, j)
}

type keptModuleJSON struct {
	ID     core.ModuleID `json:"id"`
	KeptIn int           `json:"kept_in"` // how many accounts still have a switch row of it
}

// keptModules is GET /api/admin/modules/kept: the ids that are not deployed but still have families' switch rows
// (removed with their data kept). Those families cannot delete everything until the module is wiped or deployed
// again. Counts only, never which families.
func (h *Handler) keptModules(c *gin.Context) {
	list, err := h.Modules.Kept(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	out := make([]keptModuleJSON, 0, len(list))
	for _, k := range list {
		out = append(out, keptModuleJSON{ID: k.ID, KeptIn: k.Accounts})
	}
	c.JSON(http.StatusOK, out)
}

// setSecrets is PUT /api/admin/modules/{id}/secrets (step-up) → 204. Values go to the deployer only; the audit
// keeps the names.
func (h *Handler) setSecrets(c *gin.Context) {
	var body valuesBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	err := h.Modules.SetSecrets(c.Request.Context(), core.ModuleID(c.Param("id")), body.Values, viewer(c).Person.ID,
		h.ip(c))
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	noContent(c)
}

// setVisibility is PUT /api/admin/modules/{id}/visibility (step-up) → the module row.
func (h *Handler) setVisibility(c *gin.Context) {
	var body visibilityJSON
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	id := core.ModuleID(c.Param("id"))
	m, err := h.Modules.SetVisibility(ctx, id, core.Visibility{All: body.All, Accounts: body.Accounts},
		viewer(c).Person.ID, h.ip(c))
	if errors.Is(err, core.ErrNotFound) {
		h.fail(c, errNoModule)
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	counts, err := h.Modules.EnabledCounts(ctx, []core.Module{m})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, adminModuleOf(m, counts[m.ID]))
}

// job is GET /api/admin/jobs/{id}.
func (h *Handler) job(c *gin.Context) {
	j, err := h.Modules.Job(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	c.JSON(http.StatusOK, j)
}

type allowlistJSON struct {
	Patterns []string `json:"patterns"`
}

// allowlist is GET /api/admin/allowlist (read-only; only `deployer allow` on the server changes it).
func (h *Handler) allowlist(c *gin.Context) {
	p, err := h.Modules.Allowlist(c.Request.Context())
	if err != nil {
		h.failDeployer(c, err)
		return
	}
	if p == nil {
		p = []string{}
	}
	c.JSON(http.StatusOK, allowlistJSON{Patterns: p})
}
