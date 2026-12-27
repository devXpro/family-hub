package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The calls of the request channel (docs/CONTRACT.md, "Module requests"): the hub polls a module for what it wants
// and posts each result back. internal/modreq makes them through the Caller. Both name nobody (scope requests).
const (
	// maxRequestsBytes caps an answer of GET /hub/v1/requests: a full batch of the longest args, and room for the
	// rest.
	maxRequestsBytes = contract.RequestsMaxBatch*(contract.RequestMaxArgs+1<<10) + 4<<10
	// requestsSlack is how much longer than its wait a poll may take.
	requestsSlack = 10 * time.Second
	// requestResultTimeout bounds one post of a result.
	requestResultTimeout = 10 * time.Second
)

// Requests is GET /hub/v1/requests?wait_s=<wait> of module m (scope requests, clt hub, no account or person). An
// answer larger than maxRequestsBytes, or one that is not a contract.Requests, is an *UpstreamError.
func (c *Caller) Requests(ctx context.Context, m core.ModuleID, wait int) (contract.Requests, error) {
	wait = min(max(wait, 0), contract.RequestsMaxWait)
	var out contract.Requests
	// Debug: the hub keeps a poll open to every module that declares requests, forever.
	err := c.callLimit(ctx, zapcore.DebugLevel, m, subject{}, contract.ScopeRequests, http.MethodGet,
		contract.PathRequests+"?wait_s="+strconv.Itoa(wait), nil, time.Duration(wait)*time.Second+requestsSlack,
		maxRequestsBytes, &out)
	if err != nil {
		return contract.Requests{}, err
	}
	return out, nil
}

// RequestResult is POST /hub/v1/requests/{id}/result of module m with r (scope requests).
func (c *Caller) RequestResult(ctx context.Context, m core.ModuleID, id string, r contract.RequestResult) error {
	if !contract.RequestIDPattern.MatchString(id) {
		return fmt.Errorf("gateway: %q is no request id", id)
	}
	body, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("gateway: encode the result: %w", err)
	}
	return c.callLimit(ctx, zapcore.DebugLevel, m, subject{}, contract.ScopeRequests, http.MethodPost,
		contract.RequestResultPath(id), body, requestResultTimeout, 0, nil)
}
