package deployclient

import (
	"context"
	"net/http"
	"net/url"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// The hub's side of the deployer's resources API (GET /v1/resources, GET /v1/resources/disk, POST /v1/disk/clean),
// for the superadmin's «Ресурсы» page and the resource alerts. The wire types are deployapi's.

// Resources reads the memory and CPU of the machine and of every container of the hub, from the deployer's latest
// sample; history adds each container's last hour. watch is for a page that shows the numbers live: it keeps the
// deployer sampling every 2 s for the next 30 s; a background check leaves it off.
func (c *Client) Resources(ctx context.Context, history, watch bool) (deployapi.Resources, error) {
	q := url.Values{}
	if history {
		q.Set("history", "1")
	}
	if watch {
		q.Set("watch", "1")
	}
	target := "/v1/resources"
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	var out deployapi.Resources
	return out, c.do(ctx, http.MethodGet, target, nil, &out, DefaultTimeout)
}

// Disk reads the disk as the deployer measured it last (every few minutes; a read older than a minute starts a new
// measure in the background, which a later read sees). Before the first measure the deployer answers 503.
func (c *Client) Disk(ctx context.Context) (deployapi.Disk, error) {
	var out deployapi.Disk
	return out, c.do(ctx, http.MethodGet, "/v1/resources/disk", nil, &out, DefaultTimeout)
}

// CleanDisk starts the clean job, which removes what the hub no longer needs (deployapi.Reclaimable). It is an error
// that is core.ErrConflict while a deploy or another clean runs.
func (c *Client) CleanDisk(ctx context.Context) (deployapi.Job, error) {
	var out deployapi.Job
	return out, c.do(ctx, http.MethodPost, "/v1/disk/clean", nil, &out, DefaultTimeout)
}
