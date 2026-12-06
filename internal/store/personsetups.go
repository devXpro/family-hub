package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/devXpro/family-hub/internal/core"
)

// personSetupDoc is a document of person_setups: ids and a time only.
type personSetupDoc struct {
	ID        string    `bson:"_id"` // account id + "|" + module id + "|" + person id
	AccountID string    `bson:"account_id"`
	ModuleID  string    `bson:"module_id"`
	PersonID  string    `bson:"person_id"`
	UpdatedAt time.Time `bson:"updated_at"`
}

func personSetupKey(a core.AccountID, m core.ModuleID, p core.PersonID) string {
	return accountModuleKey(a, m) + "|" + string(p)
}

type personSetupStore struct{ s *Store }

// Put inserts or replaces the record of (account, module, person).
func (st personSetupStore) Put(ctx context.Context, ps core.PersonSetup) error {
	key := personSetupKey(ps.Account, ps.Module, ps.Person)
	return st.s.c(colPersonSetups).upsert(ctx, key, personSetupDoc{ID: key, AccountID: string(ps.Account),
		ModuleID: string(ps.Module), PersonID: string(ps.Person), UpdatedAt: ps.UpdatedAt})
}

func (st personSetupStore) Has(ctx context.Context, a core.AccountID, m core.ModuleID, p core.PersonID) (bool, error) {
	_, err := findOne[personSetupDoc](ctx, st.s.c(colPersonSetups), idIs(personSetupKey(a, m, p)))
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (st personSetupStore) ListByPerson(ctx context.Context, a core.AccountID, p core.PersonID) ([]core.ModuleID,
	error) {
	docs, err := findAll[personSetupDoc](ctx, st.s.c(colPersonSetups),
		bson.D{{Key: "account_id", Value: string(a)}, {Key: "person_id", Value: string(p)}}, kv("module_id", 1))
	if err != nil {
		return nil, err
	}
	out := make([]core.ModuleID, len(docs))
	for i, d := range docs {
		out[i] = core.ModuleID(d.ModuleID)
	}
	return out, nil
}

// Delete removes the record of (account, module, person); a missing one is not an error.
func (st personSetupStore) Delete(ctx context.Context, a core.AccountID, m core.ModuleID, p core.PersonID) error {
	return st.s.c(colPersonSetups).deleteMany(ctx, idIs(personSetupKey(a, m, p)))
}

// DeleteModule removes every record of module m.
func (st personSetupStore) DeleteModule(ctx context.Context, m core.ModuleID) error {
	return st.s.c(colPersonSetups).deleteMany(ctx, kv("module_id", string(m)))
}
