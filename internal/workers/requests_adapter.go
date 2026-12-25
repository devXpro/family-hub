package workers

// The workers' ops of the hub-opened requests channel (docs/CONTRACT.md, "Module requests"; internal/modreq). Ops
// gives them in a shape of this package's own; modreq_ops.go registers them with modreq's registry. The module is
// always the module the hub polled, never a value from the args, and the request's id makes a re-offered
// workers.create idempotent (Create).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Op handles one op of the requests channel for module (the one polled), made by the request requestID, with the
// request's raw args (nil when it had none).
type Op func(ctx context.Context, module core.ModuleID, requestID string, args json.RawMessage) Reply

// Ops returns workers.create, workers.list, workers.delete and workers.hold. Args that are not the op's are 400 invalid.
func (s *Service) Ops() map[string]Op {
	return map[string]Op{
		contract.OpWorkersCreate: func(ctx context.Context, m core.ModuleID, requestID string, raw json.RawMessage) Reply {
			var args contract.WorkerCreate
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.Create(ctx, m, requestID, args)
		},
		contract.OpWorkersList: func(ctx context.Context, m core.ModuleID, _ string, raw json.RawMessage) Reply {
			var args struct{}
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.List(ctx, m)
		},
		contract.OpWorkersDelete: func(ctx context.Context, m core.ModuleID, _ string, raw json.RawMessage) Reply {
			var args contract.WorkerDelete
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.Delete(ctx, m, args)
		},
		contract.OpWorkersHold: func(ctx context.Context, m core.ModuleID, _ string, raw json.RawMessage) Reply {
			var args contract.WorkerHold
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.Hold(ctx, m, args)
		},
	}
}

// decodeArgs reads an op's args strictly: one JSON object of the op's fields; none (null or empty) is {}.
func decodeArgs(raw json.RawMessage, v any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	if raw[0] != '{' {
		return errors.New("the args are not an object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}
