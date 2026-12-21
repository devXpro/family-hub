package deployclient

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// WorkerTimeout bounds starting a worker: the deployer may wait for its module's other work, then runs the firewall
// helper and starts the container.
const WorkerTimeout = time.Minute

// CreateWorker starts a worker and answers its address once its container has started. The request carries the
// worker's token, which only the deployer's socket sees.
func (c *Client) CreateWorker(ctx context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error) {
	var out deployapi.WorkerStarted
	return out, c.do(ctx, http.MethodPost, "/v1/workers", req, &out, WorkerTimeout)
}

// DeleteWorker stops and removes a worker; one that is gone already is no error.
func (c *Client) DeleteWorker(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/workers/"+url.PathEscape(id), nil, nil, DefaultTimeout)
}

// Workers lists every worker container the deployer has.
func (c *Client) Workers(ctx context.Context) ([]deployapi.WorkerInfo, error) {
	var out []deployapi.WorkerInfo
	return out, c.do(ctx, http.MethodGet, "/v1/workers", nil, &out, DefaultTimeout)
}
