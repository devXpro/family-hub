package workers

// The workers' ops in internal/modreq's registry: the hub's fx graph (cmd/hub/app/app.go) appends ModreqOps, and
// modreq.RequestID(ctx) is the id of the request being run ("" if none).

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/modreq"
)

// ModreqOps provides the workers' ops to modreq's Fx group of ops.
var ModreqOps = fx.Provide(fx.Annotate(modreqOps, fx.ResultTags(`group:"`+modreq.GroupOps+`,flatten"`)))

// modreqOps are workers.create, workers.list and workers.delete as modreq.Op: the polled module is m.ID, the request
// id the one modreq runs.
func modreqOps(s *Service) []modreq.Op {
	ops := s.Ops()
	out := make([]modreq.Op, 0, len(ops))
	for _, name := range slices.Sorted(maps.Keys(ops)) {
		op := ops[name]
		out = append(out, modreq.Op{Name: name,
			Handler: func(ctx context.Context, m modreq.Ref, args json.RawMessage) (int, string, any) {
				r := op(ctx, m.ID, modreq.RequestID(ctx), args)
				return r.Status, r.Error, r.Result
			}})
	}
	return out
}
