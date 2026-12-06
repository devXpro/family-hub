package gateway

// At start the gateway looks for the connections of native apps the hub does not declare (FH_NATIVE_APPS): their
// calls to the app API are refused, and their clients cannot authorize again, until the app is declared. A hub that
// had its app built in (before FH_NATIVE_APPS) and starts without the variable set is that case, so the check names
// each such app and counts its connections in an error line. It changes and revokes nothing.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// appCheckTimeout bounds the start check of the native apps.
const appCheckTimeout = time.Minute

// appStore is what the start check reads: the accounts, their live grants (the connections) and the grants' clients.
// core.Store implements it.
type appStore interface {
	Accounts() core.AccountStore
	OAuth() core.OAuthStore
}

// undeclaredApp is what the hub holds of a native app it does not declare.
type undeclaredApp struct {
	clients     map[core.ClientID]bool
	accounts    map[core.AccountID]bool
	connections int // live grants
}

// appCheckHook runs checkApps in the background from the start, so a slow store never holds the start up; the stop
// cancels it and waits for it.
func appCheckHook(st appStore, apps core.NativeApps, log *zap.Logger) fx.Hook {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	return fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				ctx, stop := context.WithTimeout(ctx, appCheckTimeout)
				defer stop()
				checkApps(ctx, st, apps, log)
			}()
			return nil
		},
		OnStop: func(stopping context.Context) error {
			cancel()
			select {
			case <-done:
			case <-stopping.Done():
			}
			return nil
		},
	}
}

// checkApps logs the native apps the hub declares, and an error for each app with connections that it does not
// declare: the app's id and how many clients, connections and accounts it has, never who. A store that fails is a
// warning; the check never stops the hub.
func checkApps(ctx context.Context, st appStore, apps core.NativeApps, log *zap.Logger) {
	ids := make([]string, 0, len(apps))
	for _, a := range apps {
		ids = append(ids, a.ID)
	}
	log.Info("native apps declared (FH_NATIVE_APPS)", zap.Strings("apps", ids))
	found, err := undeclaredApps(ctx, st, apps)
	if err != nil {
		log.Warn("the connections of native apps the hub does not declare could not be checked", zap.Error(err))
		return
	}
	for _, id := range slices.Sorted(maps.Keys(found)) {
		u := found[id]
		log.Error("a native app with connections is not declared in FH_NATIVE_APPS: its calls to the app API are "+
			"refused until it is", zap.String("app", id), zap.Int("clients", len(u.clients)),
			zap.Int("connections", u.connections), zap.Int("accounts", len(u.accounts)))
	}
}

// undeclaredApps returns, by app id, the connections (live grants) of native apps' clients whose app is not one of
// apps. A client without a live grant holds no connection and is not counted.
func undeclaredApps(ctx context.Context, st appStore, apps core.NativeApps) (map[string]*undeclaredApp, error) {
	accounts, err := st.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the accounts: %w", err)
	}
	found := map[string]*undeclaredApp{}
	appOf := map[core.ClientID]string{} // the undeclared app of each client seen, "" for any other client
	for _, acc := range accounts {
		grants, err := st.OAuth().ListGrantsByAccount(ctx, acc.ID)
		if err != nil {
			return nil, fmt.Errorf("listing the grants of an account: %w", err)
		}
		for _, g := range grants {
			id, seen := appOf[g.ClientID]
			if !seen {
				if id, err = undeclaredAppOf(ctx, st.OAuth(), g.ClientID, apps); err != nil {
					return nil, err
				}
				appOf[g.ClientID] = id
			}
			if id == "" {
				continue
			}
			u := found[id]
			if u == nil {
				u = &undeclaredApp{clients: map[core.ClientID]bool{}, accounts: map[core.AccountID]bool{}}
				found[id] = u
			}
			u.clients[g.ClientID] = true
			u.accounts[g.AccountID] = true
			u.connections++
		}
	}
	return found, nil
}

// undeclaredAppOf returns the id of the native app of client id when apps does not declare it, else "" (also for a
// client that is gone).
func undeclaredAppOf(ctx context.Context, st core.OAuthStore, id core.ClientID, apps core.NativeApps) (string, error) {
	cl, err := st.GetClient(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading a client: %w", err)
	}
	app, isApp := core.AppIDOf(cl.Assistant)
	if _, declared := apps.AppOf(cl.Assistant); !isApp || declared {
		return "", nil
	}
	return app, nil
}
