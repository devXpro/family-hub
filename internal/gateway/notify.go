package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The notification calls (docs/CONTRACT.md, "Notifications"): the hub pulls a module's outbox, acknowledges what it
// stored, and reports one result per item. internal/notify makes them through the Caller.
const (
	// maxOutboxBytes caps an answer of GET /hub/v1/outbox: 100 items at their longest are about 700 KiB.
	maxOutboxBytes = 1 << 20
	// outboxSlack is how much longer than its wait an outbox request may take.
	outboxSlack = 10 * time.Second
	// ackTimeout bounds an acknowledgement.
	ackTimeout = 15 * time.Second
	// resultTimeout bounds a result: a module that answers slowly delays only its own results (internal/notify runs
	// a results loop per module), and the hub tries again later.
	resultTimeout = 5 * time.Second
)

// Outbox is GET /hub/v1/outbox?wait=<wait> of module m (scope outbox, clt hub, no account or person). An answer
// larger than maxOutboxBytes, or one that is not an Outbox, is an *UpstreamError.
func (c *Caller) Outbox(ctx context.Context, m core.ModuleID, wait int) (contract.Outbox, error) {
	wait = min(max(wait, 0), contract.OutboxMaxWait)
	var out contract.Outbox
	// Debug: the hub asks every module that declares notify about once every 25 s, forever.
	err := c.callLimit(ctx, zapcore.DebugLevel, m, subject{}, contract.ScopeOutbox, http.MethodGet,
		contract.PathOutbox+"?wait="+strconv.Itoa(wait), nil, time.Duration(wait)*time.Second+outboxSlack,
		maxOutboxBytes, &out)
	if err != nil {
		return contract.Outbox{}, err
	}
	return out, nil
}

// OutboxAck is POST /hub/v1/outbox/ack of module m with ids (at most contract.OutboxMaxAck; scope outbox).
func (c *Caller) OutboxAck(ctx context.Context, m core.ModuleID, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > contract.OutboxMaxAck {
		return fmt.Errorf("gateway: an acknowledgement holds at most %d ids", contract.OutboxMaxAck)
	}
	body, err := json.Marshal(contract.OutboxAck{IDs: ids})
	if err != nil {
		return fmt.Errorf("gateway: encode the acknowledgement: %w", err)
	}
	return c.callLimit(ctx, zapcore.DebugLevel, m, subject{}, contract.ScopeOutbox, http.MethodPost,
		contract.PathOutboxAck, body, ackTimeout, 0, nil)
}

// NotifyResult is POST /hub/v1/notify/result of module m (scope notify), with the identity of person p of account a:
// the item's own.
func (c *Caller) NotifyResult(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID,
	r contract.NotifyResult) error {
	if a == "" || p == "" {
		return errors.New("gateway: a result needs the item's account and person")
	}
	body, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("gateway: encode the result: %w", err)
	}
	return c.callLimit(ctx, zapcore.DebugLevel, m, subject{person: p, account: a}, contract.ScopeNotify,
		http.MethodPost, contract.PathNotifyResult, body, resultTimeout, 0, nil)
}
