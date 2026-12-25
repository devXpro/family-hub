// Package store implements core.Store on MongoDB: the gatekeeper's store (store/mongostore of
// MCP Gatekeeper) keeps accounts, people, passkeys, sessions, invites, OAuth and the audit, and this package keeps the
// hub's own collections next to them, in the same database: modules, account_modules, person_erases, module_alerts,
// hub_settings, person_setups and live_sessions.
//
// The store assumes a replica set, so Tx and the delete cascades run in real transactions. A transaction travels in
// the context: Tx hands fn a context bound to it, and every call made with that context joins it, on the gatekeeper's
// sub-stores and on Modules and PersonErases alike. Deleting an account runs the hub's cascade inside the same
// transaction: the account's module switches go, and so do its place in the visibility lists of the modules and its
// person erases, module alerts and person setups; deleting a module deletes its module alerts and live sessions. Deleting a person through People() queues the person's erase from the modules (person_erases) in the
// same transaction. Mongo keeps times with millisecond precision, so a time read back is the time written, truncated
// to the millisecond and in UTC.
//
// Conventions of the hub's collections:
//   - a write to one entity that does not exist returns core.ErrNotFound, except DeleteAccountModule, which is
//     idempotent;
//   - the Put and Set methods insert or replace.
package store

import (
	"context"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/store/mongostore"

	"github.com/devXpro/family-hub/internal/core"
)

// The hub's collection names. The gatekeeper's are mongostore's (accounts, people, …, audit, schema_migrations).
const (
	colModules        = "modules"
	colAccountModules = "account_modules"
	colPersonErases   = "person_erases"
	colModuleAlerts   = "module_alerts"
	colHubSettings    = "hub_settings"
	colPersonSetups   = "person_setups"
	colTabPins        = "tab_pins"
	colBundleChoices  = "bundle_choices"
	// colNotifyDevices, colNotifySwitches and colNotifyItems are in notify.go.
)

// Store is core.Store on MongoDB: the gatekeeper's mongostore with the hub's collections in the same database.
type Store struct {
	*mongostore.Store
	client *mongo.Client
	db     *mongo.Database
	log    *zap.Logger
	// key seals the secrets of hub_settings (WithSettingsKey); without one a secret can be read only if it is plain,
	// and none can be written.
	key *SettingsKey
	// unreadable is set once a sealed secret did not open, so that is logged once.
	unreadable atomic.Bool
}

var _ core.Store = (*Store)(nil)

// c returns the collection name. Its calls join the transaction their context carries, if any: the driver takes the
// session from the context.
func (s *Store) c(name string) col { return col{c: s.db.Collection(name)} }

// Modules returns the module store.
func (s *Store) Modules() core.ModuleStore { return moduleStore{s} }

// PersonErases returns the queue of person erases.
func (s *Store) PersonErases() core.PersonEraseStore { return personEraseStore{s} }

// ModuleAlerts returns the admin alerts of the watched modules.
func (s *Store) ModuleAlerts() core.ModuleAlertStore { return moduleAlertStore{s} }

// PersonSetups returns the records of who is connected to a person-scoped module.
func (s *Store) PersonSetups() core.PersonSetupStore { return personSetupStore{s} }

// TabPins returns the people's pinned module tabs.
func (s *Store) TabPins() core.TabPinStore { return tabPinStore{s} }

// Bundles returns the people's bundle choices.
func (s *Store) Bundles() core.BundleStore { return bundleStore{s} }

// Settings returns the hub's own settings.
func (s *Store) Settings() core.SettingsStore { return settingsStore{s} }

// People returns the gatekeeper's person store, whose Delete also queues the person's erase (personStore).
func (s *Store) People() core.PersonStore { return personStore{PersonStore: s.Store.People(), s: s} }

// Close disconnects from Mongo.
func (s *Store) Close() error {
	_ = s.Store.Close() // the client is the hub's: mongostore leaves it connected
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.client.Disconnect(ctx)
}
