package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/devXpro/family-hub/internal/core"
)

type visibilityDoc struct {
	All      bool     `bson:"all"`
	Accounts []string `bson:"accounts"`
}

type moduleDoc struct {
	ID         string        `bson:"_id"`
	Name       string        `bson:"name"`
	Repo       string        `bson:"repo"`
	Path       string        `bson:"path"`
	Commit     string        `bson:"commit"`
	Tag        string        `bson:"tag,omitempty"` // absent in records written by an earlier version
	Version    string        `bson:"version"`
	Manifest   []byte        `bson:"manifest"`
	State      string        `bson:"state"`
	Upstream   string        `bson:"upstream"`
	Visibility visibilityDoc `bson:"visibility"`
	DeployedAt time.Time     `bson:"deployed_at"`
	UpdatedAt  time.Time     `bson:"updated_at"`
}

func newModuleDoc(m core.Module) moduleDoc {
	accounts := make([]string, len(m.Visibility.Accounts))
	for i, a := range m.Visibility.Accounts {
		accounts[i] = string(a)
	}
	return moduleDoc{
		ID: string(m.ID), Name: m.Name, Repo: m.Repo, Path: m.Path, Commit: m.Commit, Tag: m.Tag, Version: m.Version,
		Manifest: m.Manifest, State: string(m.State), Upstream: m.Upstream,
		Visibility: visibilityDoc{All: m.Visibility.All, Accounts: accounts},
		DeployedAt: m.DeployedAt, UpdatedAt: m.UpdatedAt,
	}
}

func (d moduleDoc) toCore() core.Module {
	m := core.Module{
		ID: core.ModuleID(d.ID), Name: d.Name, Repo: d.Repo, Path: d.Path, Commit: d.Commit, Tag: d.Tag, Version: d.Version,
		Manifest: d.Manifest, State: core.ModuleState(d.State), Upstream: d.Upstream,
		Visibility: core.Visibility{All: d.Visibility.All},
		DeployedAt: utc(d.DeployedAt), UpdatedAt: utc(d.UpdatedAt),
	}
	for _, a := range d.Visibility.Accounts {
		m.Visibility.Accounts = append(m.Visibility.Accounts, core.AccountID(a))
	}
	return m
}

// accountModuleDoc is a document of account_modules. The access fields are absent in rows written before per-person
// access and in every row open to the whole family, so such a row reads as the whole family: no migration.
type accountModuleDoc struct {
	ID             string    `bson:"_id"` // account id + "|" + module id
	AccountID      string    `bson:"account_id"`
	ModuleID       string    `bson:"module_id"`
	Enabled        bool      `bson:"enabled"`
	Configured     bool      `bson:"configured"`
	AccessSelected bool      `bson:"access_selected,omitempty"`
	AccessPeople   []string  `bson:"access_people,omitempty"`
	UpdatedAt      time.Time `bson:"updated_at"`
}

func accountModuleKey(a core.AccountID, m core.ModuleID) string { return string(a) + "|" + string(m) }

func newAccountModuleDoc(am core.AccountModule) accountModuleDoc {
	key := accountModuleKey(am.AccountID, am.ModuleID)
	d := accountModuleDoc{ID: key, AccountID: string(am.AccountID), ModuleID: string(am.ModuleID), Enabled: am.Enabled,
		Configured: am.Configured, AccessSelected: am.Access.Selected, UpdatedAt: am.UpdatedAt}
	for _, p := range am.Access.People {
		d.AccessPeople = append(d.AccessPeople, string(p))
	}
	return d
}

func (d accountModuleDoc) toCore() core.AccountModule {
	am := core.AccountModule{
		AccountID: core.AccountID(d.AccountID), ModuleID: core.ModuleID(d.ModuleID), Enabled: d.Enabled,
		Configured: d.Configured, Access: core.ModuleAccess{Selected: d.AccessSelected}, UpdatedAt: utc(d.UpdatedAt),
	}
	for _, p := range d.AccessPeople {
		am.Access.People = append(am.Access.People, core.PersonID(p))
	}
	return am
}

type moduleStore struct{ s *Store }

// Put inserts the module or replaces the one with the same id.
func (m moduleStore) Put(ctx context.Context, mod core.Module) error {
	return m.s.c(colModules).upsert(ctx, string(mod.ID), newModuleDoc(mod))
}

func (m moduleStore) Get(ctx context.Context, id core.ModuleID) (core.Module, error) {
	d, err := findOne[moduleDoc](ctx, m.s.c(colModules), idIs(string(id)))
	if err != nil {
		return core.Module{}, err
	}
	return d.toCore(), nil
}

func (m moduleStore) List(ctx context.Context) ([]core.Module, error) {
	docs, err := findAll[moduleDoc](ctx, m.s.c(colModules), bson.D{}, kv("_id", 1))
	if err != nil {
		return nil, err
	}
	out := make([]core.Module, len(docs))
	for i, d := range docs {
		out[i] = d.toCore()
	}
	return out, nil
}

// Delete removes the module, its admin alerts and its live sessions, in one transaction. The per-account switches and
// the grants stay: the caller revokes the grants (see OAuthStore.RevokeGrantsByResource), and a redeploy with the data
// kept finds the switches as they were.
func (m moduleStore) Delete(ctx context.Context, id core.ModuleID) error {
	return m.s.Tx(ctx, func(ctx context.Context) error {
		if err := m.s.c(colModules).deleteOne(ctx, idIs(string(id))); err != nil {
			return err
		}
		if err := m.s.c(colModuleAlerts).deleteMany(ctx, kv("module_id", string(id))); err != nil {
			return err
		}
		return m.s.c(colLiveSessions).deleteMany(ctx, kv("module_id", string(id)))
	})
}

// SetAccountModule inserts or replaces the switch of (account, module), its access included.
func (m moduleStore) SetAccountModule(ctx context.Context, am core.AccountModule) error {
	d := newAccountModuleDoc(am)
	return m.s.c(colAccountModules).upsert(ctx, d.ID, d)
}

func (m moduleStore) GetAccountModule(ctx context.Context, a core.AccountID, mod core.ModuleID) (core.AccountModule, error) {
	d, err := findOne[accountModuleDoc](ctx, m.s.c(colAccountModules), idIs(accountModuleKey(a, mod)))
	if err != nil {
		return core.AccountModule{}, err
	}
	return d.toCore(), nil
}

// DeleteAccountModule removes the switch of (account, module); a missing one is not an error.
func (m moduleStore) DeleteAccountModule(ctx context.Context, a core.AccountID, mod core.ModuleID) error {
	err := m.s.c(colAccountModules).deleteOne(ctx, idIs(accountModuleKey(a, mod)))
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}

func (m moduleStore) ListAccountModules(ctx context.Context, a core.AccountID) ([]core.AccountModule, error) {
	docs, err := findAll[accountModuleDoc](ctx, m.s.c(colAccountModules), kv("account_id", string(a)), kv("module_id", 1))
	if err != nil {
		return nil, err
	}
	out := make([]core.AccountModule, len(docs))
	for i, d := range docs {
		out[i] = d.toCore()
	}
	return out, nil
}
