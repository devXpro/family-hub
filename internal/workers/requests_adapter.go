package workers

// INTEGRATION ADAPTER (browser/workers → internal/modreq of browser/live). The module asks for its workers over
// the hub-opened requests channel (briefs/P5-requests-channel.md), which internal/modreq serves; that package is not
// on this branch. Ops gives the three ops in the one shape every dispatcher can take, and the orchestrator wires
// them into modreq's registry when the branches merge, e.g.
//
//	for op, h := range workersSvc.Ops() { registry.Register(op, adapt(h)) }
//
// The module is always the module the hub polled, never a value from the args.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Op handles one op of the requests channel for module (the one polled) with the request's raw args.
type Op func(ctx context.Context, module core.ModuleID, args json.RawMessage) Reply

// Ops returns workers.create, workers.list and workers.delete. Args that are not the op's are 400 invalid.
func (s *Service) Ops() map[string]Op {
	return map[string]Op{
		contract.OpWorkersCreate: func(ctx context.Context, m core.ModuleID, raw json.RawMessage) Reply {
			var args contract.WorkerCreate
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.Create(ctx, m, args)
		},
		contract.OpWorkersList: func(ctx context.Context, m core.ModuleID, raw json.RawMessage) Reply {
			var args struct{}
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.List(ctx, m)
		},
		contract.OpWorkersDelete: func(ctx context.Context, m core.ModuleID, raw json.RawMessage) Reply {
			var args contract.WorkerDelete
			if err := decodeArgs(raw, &args); err != nil {
				return invalid()
			}
			return s.Delete(ctx, m, args)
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
