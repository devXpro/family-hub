package store

import (
	"context"

	"go.uber.org/fx"
	"go.uber.org/zap"

	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/live"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/internal/workers"
)

// Module provides core.Store, the same store as the gatekeeper's store.Store for its packages, its
// notify.Store for the notification service, its live.Store for the live relay, its tunnels.Store for the tunnels
// and its workers.Store for the workers. It needs a Config, the *SettingsKey (LoadSettingsKey) and a *zap.Logger in
// the graph (LoadConfig makes a Config from the environment).
// The connection is checked and migrated in the Fx start hook, and closed in the stop hook.
var Module = fx.Module("store",
	fx.Provide(
		fx.Annotate(newFx, fx.As(new(core.Store)), fx.As(fx.Self())),
		func(s core.Store) gkstore.Store { return s },
		func(s *Store) notify.Store { return s.Notify() },
		func(s *Store) live.Store { return s.Live() },
		func(s *Store) tunnels.Store { return s.TunnelStore() },
		func(s *Store) workers.Store { return s.Workers() },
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
		OnStart: func(ctx context.Context) error { return s.InitWhenReady(ctx, StartWait, startRetry) },
		OnStop:  func(context.Context) error { return s.Close() },
	})
	return s, nil
}
