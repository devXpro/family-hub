package store

import (
	"context"

	"go.uber.org/fx"
	"go.uber.org/zap"

	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/core"
)

// Module provides core.Store, and the same store as the gatekeeper's store.Store for its packages. It needs a Config,
// the *SettingsKey (LoadSettingsKey) and a *zap.Logger in the graph (LoadConfig makes a Config from the environment).
// The connection is checked and migrated in the Fx start hook, and closed in the stop hook.
var Module = fx.Module("store",
	fx.Provide(
		fx.Annotate(newFx, fx.As(new(core.Store))),
		func(s core.Store) gkstore.Store { return s },
	),
)

func newFx(lc fx.Lifecycle, cfg Config, key *SettingsKey, log *zap.Logger) (*Store, error) {
	uri, err := readURI(cfg.URIFile)
	if err != nil {
		return nil, err
	}
	s, err := New(uri, cfg, log.Named("store"), WithSettingsKey(key))
	if err != nil {
		return nil, err
	}
	lc.Append(fx.Hook{
		OnStart: s.Init,
		OnStop:  func(context.Context) error { return s.Close() },
	})
	return s, nil
}
