package gateway

import (
	"context"
	"net/http"
	"time"

	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	// usageTimeout bounds GET /hub/v1/usage: a module answers from what it measured (it caches its own count).
	usageTimeout = 10 * time.Second
	// maxUsageBytes caps its answer: ten thousand accounts at their longest are well below it.
	maxUsageBytes = 1 << 20
)

// Usage is GET /hub/v1/usage of module m (scope usage, clt hub, no account or person; docs/CONTRACT.md "Usage"): the
// bytes it keeps for each account and the bytes no one owns. An answer larger than maxUsageBytes, or one that is not
// a contract.Usage, is an *UpstreamError. The caller asks only a module whose manifest declares usage.
func (c *Caller) Usage(ctx context.Context, m core.ModuleID) (contract.Usage, error) {
	var out contract.Usage
	// Debug: the hub asks each reporting module at most every 10 minutes, while the superadmin looks.
	if err := c.callLimit(ctx, zapcore.DebugLevel, m, subject{}, contract.ScopeUsage, http.MethodGet,
		contract.PathUsage, nil, usageTimeout, maxUsageBytes, &out); err != nil {
		return contract.Usage{}, err
	}
	return out, nil
}
