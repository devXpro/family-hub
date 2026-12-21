package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ReleaseWorker asks module m to let worker id of person p of account a go: POST /hub/v1/workers/{id}/release
// (docs/CONTRACT.md, "Workers") with {"reason": reason}, signed with scope workers and the worker's account and person,
// no name or role. A 2xx, and a 404 for a worker the module does not know, mean the module took it; the hub removes the
// worker after its grace either way (internal/workers).
func (c *Caller) ReleaseWorker(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, id,
	reason string) error {
	if a == "" || p == "" || id == "" {
		return errors.New("gateway: a release needs the account, the person and the worker")
	}
	body, err := json.Marshal(contract.WorkerRelease{Reason: reason})
	if err != nil {
		return fmt.Errorf("gateway: encode the release: %w", err)
	}
	err = c.call(ctx, m, subject{person: p, account: a}, contract.ScopeWorkers, http.MethodPost,
		contract.WorkerReleasePath(id), body, c.opts.StatusTimeout, nil)
	if ue, ok := errors.AsType[*UpstreamError](err); ok && ue.Status == http.StatusNotFound {
		return nil
	}
	return err
}
