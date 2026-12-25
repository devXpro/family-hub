package workers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Audit actions of the superadmin routes.
const (
	ActionLimit = "module.workers.limit"
	ActionStop  = "module.worker.stop"
)

// adminWorkerJSON is one worker as the superadmin sees it: the family's and the person's names, never their ids.
type adminWorkerJSON struct {
	ID     string `json:"id"`
	Worker string `json:"worker"`
	Family string `json:"family"`
	Person string `json:"person"`
	// Color is the person's contract.PeoplePalette index in their own family's order (core.FamilyColors), so a person
	// has one colour on every screen; null for a person who is gone.
	Color *int      `json:"color"`
	Since time.Time `json:"since"`
	State string    `json:"state"`
	// HoldUntil is the module's hold (contract.OpWorkersHold) while it is ahead, else null.
	HoldUntil *time.Time `json:"hold_until"`
}

// adminKindJSON is one kind of worker of a module: the server's limit, the manifest's max and how many run.
type adminKindJSON struct {
	Worker  string `json:"worker"`
	Limit   int    `json:"limit"`
	Max     int    `json:"max"`
	Running int    `json:"running"`
}

// adminWorkersJSON is GET /api/admin/modules/{id}/workers. Limit and Max are those of the module's first kind by
// name (a module has one, as a rule); Kinds has them all.
type adminWorkersJSON struct {
	Limit   int               `json:"limit"`
	Max     int               `json:"max"`
	Workers []adminWorkerJSON `json:"workers"`
	Kinds   []adminKindJSON   `json:"kinds"`
}

// limitBody is PUT /api/admin/modules/{id}/workers: the limit of the module's one kind, or of Worker.
type limitBody struct {
	Limit  int    `json:"limit"`
	Worker string `json:"worker,omitempty"`
}

// RegisterRoutes implements core.RouteRegistrar: the superadmin's view and handles of a module's workers, behind a
// session, the superadmin role and, for the two writes, step-up, as the admin API's other module writes.
func (s *Service) RegisterRoutes(r *gin.Engine) {
	chain := []gin.HandlerFunc{httpx.Middleware(gkpeople.NoStore), httpx.Middleware(s.d.Sessions.RequireViewer),
		httpx.Middleware(gkpeople.RequireSuperadmin)}
	step := httpx.Middleware(s.d.Sessions.RequireStepUp)
	adm := r.Group("/api/admin/modules/:id/workers", chain...)
	adm.GET("", s.adminList)
	adm.PUT("", step, s.adminSetLimit)
	adm.POST("/:wid/stop", step, s.adminStop)
}

// adminModule finds the module of the route and its manifest; ok is false once a 404 is written.
func (s *Service) adminModule(c *gin.Context) (core.ModuleID, contract.Manifest, bool) {
	id := core.ModuleID(c.Param("id"))
	_, man, err := s.d.Modules.Get(c.Request.Context(), id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, "not_found", "no such module")
		return "", contract.Manifest{}, false
	case err != nil:
		s.internal(c, err)
		return "", contract.Manifest{}, false
	case len(man.Workers) == 0:
		httpx.Error(c, http.StatusNotFound, "not_found", "the module declares no workers")
		return "", contract.Manifest{}, false
	}
	return id, man, true
}

func (s *Service) internal(c *gin.Context, err error) {
	if httpx.ClientGone(c, s.log, err) {
		return
	}
	s.log.Error("workers: a superadmin request failed", zap.String("route", c.FullPath()), zap.Error(err))
	httpx.Error(c, http.StatusInternalServerError, "internal", "internal error")
}

// adminList is GET /api/admin/modules/{id}/workers.
func (s *Service) adminList(c *gin.Context) {
	id, man, ok := s.adminModule(c)
	if !ok {
		return
	}
	out, err := s.adminView(c, id, man)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Service) adminView(c *gin.Context, id core.ModuleID, man contract.Manifest) (adminWorkersJSON, error) {
	ctx := c.Request.Context()
	limits, err := s.limits(ctx, id, man)
	if err != nil {
		return adminWorkersJSON{}, err
	}
	recs, err := s.recordsOf(ctx, id)
	if err != nil {
		return adminWorkersJSON{}, err
	}
	out := adminWorkersJSON{Workers: make([]adminWorkerJSON, 0, len(recs))}
	running := map[string]int{}
	colors := map[core.AccountID]map[core.PersonID]int{} // each family's order, read once
	now := s.now()
	for _, r := range recs {
		running[r.Kind]++
		w := adminWorkerJSON{ID: r.ID, Worker: r.Kind, Family: s.familyName(c, r.Account),
			Person: s.personName(c, r.Person), Since: r.StartedAt, State: r.State}
		if _, ok := colors[r.Account]; !ok {
			colors[r.Account] = s.familyColors(c, r.Account)
		}
		if col, ok := colors[r.Account][r.Person]; ok {
			w.Color = &col
		}
		if h := r.HoldUntil; h != nil && h.After(now) {
			w.HoldUntil = h
		}
		out.Workers = append(out.Workers, w)
	}
	for i, kind := range slices.Sorted(maps.Keys(man.Workers)) {
		k := adminKindJSON{Worker: kind, Limit: limits[kind], Max: man.Workers[kind].Max, Running: running[kind]}
		if i == 0 {
			out.Limit, out.Max = k.Limit, k.Max
		}
		out.Kinds = append(out.Kinds, k)
	}
	return out, nil
}

// familyName and personName are "" for one that is gone.
func (s *Service) familyName(c *gin.Context, a core.AccountID) string {
	acc, err := s.d.Accounts.Get(c.Request.Context(), a)
	if err != nil {
		return ""
	}
	return acc.Name
}

// familyColors are the colours of family a's people in the family order; none when they cannot be read.
func (s *Service) familyColors(c *gin.Context, a core.AccountID) map[core.PersonID]int {
	people, err := s.d.People.ListByAccount(c.Request.Context(), a)
	if err != nil {
		return nil
	}
	return core.FamilyColors(people)
}

func (s *Service) personName(c *gin.Context, p core.PersonID) string {
	person, err := s.d.People.Get(c.Request.Context(), p)
	if err != nil {
		return ""
	}
	return person.Name
}

// adminSetLimit is PUT /api/admin/modules/{id}/workers {"limit": N[, "worker": kind]} (step-up): 1 <= N <= the kind's
// max. Workers above a lowered limit keep running; the next start waits for a free place.
func (s *Service) adminSetLimit(c *gin.Context) {
	id, man, ok := s.adminModule(c)
	if !ok {
		return
	}
	var body limitBody
	if !decodeBody(c, &body) {
		return
	}
	kind := body.Worker
	if kind == "" {
		if len(man.Workers) != 1 {
			httpx.Error(c, http.StatusBadRequest, "invalid", "the module has several kinds of workers: say which one")
			return
		}
		kind = slices.Collect(maps.Keys(man.Workers))[0]
	}
	w, ok := man.Workers[kind]
	switch {
	case !ok:
		httpx.Error(c, http.StatusBadRequest, "invalid", "the module has no worker of that name")
		return
	case body.Limit < 1 || body.Limit > w.Max:
		httpx.Error(c, http.StatusBadRequest, "invalid", "the limit must be 1 to "+strconv.Itoa(w.Max))
		return
	}
	ctx := c.Request.Context()
	if err := s.d.Store.SetWorkerLimit(ctx, id, kind, body.Limit, s.now()); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, ActionLimit, id, map[string]string{"worker": kind, "limit": strconv.Itoa(body.Limit)})
	out, err := s.adminView(c, id, man)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// adminStop is POST /api/admin/modules/{id}/workers/{wid}/stop (step-up): the release flow, reason admin. It answers
// 202 at once; the worker goes within the grace.
func (s *Service) adminStop(c *gin.Context) {
	id, _, ok := s.adminModule(c)
	if !ok {
		return
	}
	wid := c.Param("wid")
	ctx := c.Request.Context()
	rec, err := s.d.Store.GetWorker(ctx, wid)
	if errors.Is(err, core.ErrNotFound) || (err == nil && rec.Module != id) || !reWorkerID.MatchString(wid) {
		httpx.Error(c, http.StatusNotFound, "not_found", "no such worker")
		return
	}
	if err != nil {
		s.internal(c, err)
		return
	}
	if err := s.Release(ctx, wid, contract.ReleaseAdmin); err != nil {
		if errors.Is(err, core.ErrNotFound) {
			httpx.Error(c, http.StatusNotFound, "not_found", "no such worker")
			return
		}
		s.internal(c, err)
		return
	}
	s.audit(c, ActionStop, id, map[string]string{"worker": wid})
	c.JSON(http.StatusAccepted, gin.H{"id": wid, "state": contract.WorkerStopping})
}

// audit records a superadmin write; the hub's store stamps the actor's name.
func (s *Service) audit(c *gin.Context, action string, id core.ModuleID, detail map[string]string) {
	v, _ := core.ViewerFrom(c.Request.Context())
	e := core.AuditEntry{At: s.now(), Actor: v.Person.ID, Action: action, Target: string(id), Detail: detail,
		IP: core.ClientIP(c.Request, s.d.Site.ClientIP)}
	if err := s.d.Audit.Append(c.Request.Context(), e); err != nil {
		s.log.Error("workers: cannot audit", zap.String("action", action), zap.Error(err))
	}
}

// maxBody caps a superadmin request body.
const maxBody = 4 << 10

// decodeBody reads a JSON object body strictly; ok is false once a 400 is written.
func decodeBody(c *gin.Context, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBody))
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		err = dec.Decode(v)
	}
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "invalid", "the body must be a JSON object with limit (and worker)")
		return false
	}
	return true
}
