package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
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
