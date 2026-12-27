package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.uber.org/zap"

	gkstore "github.com/devXpro/mcp-gatekeeper/store"
	"github.com/devXpro/mcp-gatekeeper/store/mongostore"

	"github.com/devXpro/family-hub/internal/slogzap"
)

// Option tunes a Store made by New or Open.
type Option func(*Store)

// WithSettingsKey makes the store seal the secrets of hub_settings with key (LoadSettingsKey). The hub always gives
// one (store.Module).
func WithSettingsKey(key *SettingsKey) Option { return func(s *Store) { s.key = key } }

// New prepares a Store for uri without contacting the server; call Init before use. The uri holds credentials: it
// is never logged and never part of an error. log gets the migration log; nil discards.
func New(uri string, cfg Config, log *zap.Logger, opts ...Option) (*Store, error) {
	cfg = cfg.withDefaults()
	if log == nil {
		log = zap.NewNop()
	}
	client, err := mongo.Connect(options.Client().
		ApplyURI(uri).
		SetAppName("family-hub").
		SetServerSelectionTimeout(cfg.ConnectTimeout).
		SetTimeout(cfg.OpTimeout))
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", redactURI(err, uri))
	}
	db := client.Database(cfg.Database)
	gs, err := mongostore.New(mongostore.Options{
		DB: db, Cascades: []gkstore.Cascade{cascade{db: db}}, Logger: slogzap.New(log),
	})
	if err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("store: %w", err)
	}
	s := &Store{Store: gs, client: client, db: db, log: log}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// Init checks the server answers, applies the gatekeeper's migrations, creates the hub's collections and seals a bot
// token an older hub stored in plain text (sealPlainToken).
func (s *Store) Init(ctx context.Context) error {
	if err := s.Store.Init(ctx); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if err := ensureCollections(ctx, s.db); err != nil {
		return err
	}
	s.sealPlainToken(ctx)
	return nil
}

// StartWait bounds how long the hub waits for Mongo at start. After a reboot Docker starts every container at once
// (the compose file's depends_on applies to `docker compose up` only), and Mongo may need a minute or two to recover
// and become the replica set's primary; the hub waits instead of exiting and being restarted.
const StartWait = 3 * time.Minute

// startRetry is the pause between two pings while Mongo is not ready; each ping itself waits up to ConnectTimeout.
const startRetry = 2 * time.Second

// InitWhenReady runs Init once Mongo answers as the primary of its replica set: until then it pings again every
// retry, for at most wait (ctx bounds it too), and logs the wait once. An error of Init itself, a migration's, is not
// retried.
func (s *Store) InitWhenReady(ctx context.Context, wait, retry time.Duration) error {
	ping := func(ctx context.Context) error { return s.client.Ping(ctx, readpref.Primary()) }
	if err := waitReady(ctx, wait, retry, ping, s.log); err != nil {
		return err
	}
	return s.Init(ctx)
}

// waitReady calls ping until it succeeds, pausing retry between calls, for at most wait.
func waitReady(ctx context.Context, wait, retry time.Duration, ping func(context.Context) error, log *zap.Logger) error {
	deadline := time.Now().Add(wait)
	for logged := false; ; {
		err := ping(ctx)
		if err == nil {
			if logged {
				log.Info("store: Mongo answers")
			}
			return nil
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			return fmt.Errorf("store: Mongo did not answer as the primary within %s: %w", wait, err)
		}
		if !logged {
			log.Warn("store: waiting for Mongo to answer as the primary", zap.Duration("at_most", wait),
				zap.Error(err))
			logged = true
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("store: Mongo did not answer as the primary: %w", err)
		case <-time.After(retry):
		}
	}
}

// Open is New followed by Init; on an Init error the client is closed.
func Open(ctx context.Context, uri string, cfg Config, log *zap.Logger, opts ...Option) (*Store, error) {
	s, err := New(uri, cfg, log, opts...)
	if err != nil {
		return nil, err
	}
	if err := s.Init(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// redactURI hides the connection string, which may carry a password, if the driver echoes it in an error.
func redactURI(err error, uri string) error {
	if !strings.Contains(err.Error(), uri) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), uri, "<uri>"))
}
