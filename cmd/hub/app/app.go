// Package app is the hub's Fx graph: every package's module, the config each one needs, and the admin commands of
// cmd/hub. `hub serve` runs it with httpx.Serve; the e2e test runs the same graph behind a TLS test server.
package app

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/internal/live"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/internal/resources"
	"github.com/devXpro/family-hub/internal/store"
	"github.com/devXpro/family-hub/internal/tabs"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/internal/web"
	"github.com/devXpro/family-hub/internal/wellknown"
	"github.com/devXpro/family-hub/internal/workers"
)

// Options is the whole hub but the listener: add httpx.Serve to serve it. Extra options (tests) come last, e.g. an
// fx.Decorate of core.Deployer.
func Options(cfg config.Config, log *zap.Logger, extra ...fx.Option) fx.Option {
	gin.SetMode(gin.ReleaseMode) // before any package builds an engine
	return fx.Options(
		fx.WithLogger(func() fxevent.Logger {
			l := &fxevent.ZapLogger{Logger: log.Named("fx")}
			l.UseLogLevel(zapcore.DebugLevel) // the graph's wiring is debug noise; its errors stay errors
			return l
		}),
		fx.Supply(cfg, log, cfg.Site(), cfg.Store, cfg.Identity(), cfg.AdminSock(), cfg.Deployer(), cfg.HTTP(),
			cfg.NativeApps(), cfg.AppLinks(), cfg.AndroidApp(), cfg.AppConnect(), cfg.Notify()),
		fx.Provide(settingsKey, relayKey),
		fx.Supply(gateway.HubVersion(wellknown.Version)),
		store.Module,
		fx.Decorate(stampAudit),
		identity.Module,
		gatekeeper.Module,
		gateway.Module,
		bundle.Module,
		deployclient.Module,
		modules.Module,
		people.Module,
		alerts.Module,
		notify.Module,
		admin.Module,
		tabs.Module,
		web.Module,
		wellknown.Module,
		httpx.Module,
		fx.Invoke(addCommands),
		modreq.Module,
		live.Module,
		// The admin API's change of module access reaches the live relay too, besides the notification service.
		fx.Decorate(live.WithAccessWatcher),
		tunnels.Module,
		workers.Module,
		resources.Module,
		// The workers' ops on the request channel; the routes of the workers that go through a tunnel join its desired
		// state, a change of the tunnels releases the workers it would move, and new workers take their routes from
		// the tunnels (set here: an fx edge both ways would be a cycle).
		workers.ModreqOps,
		fx.Provide(func(w *workers.Service) tunnels.ExtraRoutes { return w }),
		fx.Provide(func(w *workers.Service) tunnels.WorkerRoutes { return w }),
		fx.Invoke(func(w *workers.Service, t *tunnels.Service) { w.SetRouting(t, t) }),
		fx.Options(extra...),
	)
}

// settingsKey loads, or makes, the key that seals the secrets of the hub's settings, in the keys directory next to
// the identity keys.
func settingsKey(c identity.Config, log *zap.Logger) (*store.SettingsKey, error) {
	return store.LoadSettingsKey(c.KeysDir(), log.Named("store"))
}

// relayKey loads, or makes, the hub's own key for the push relay, in the keys directory next to the identity keys.
func relayKey(c identity.Config, log *zap.Logger) (notify.RelayKey, error) {
	return notify.LoadRelayKey(c.KeysDir(), log.Named("notify"))
}
