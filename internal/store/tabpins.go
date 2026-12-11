package store

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/devXpro/family-hub/internal/core"
)

// tabPinDoc is a document of tab_pins: ids only. A pin that is off has no document.
type tabPinDoc struct {
	ID        string `bson:"_id"` // account id + "|" + person id + "|" + module id
	AccountID string `bson:"account_id"`
	PersonID  string `bson:"person_id"`
	ModuleID  string `bson:"module_id"`
}

func tabPinKey(a core.AccountID, p core.PersonID, m core.ModuleID) string {
	return string(a) + "|" + string(p) + "|" + string(m)
}

type tabPinStore struct{ s *Store }

func (st tabPinStore) Pinned(ctx context.Context, a core.AccountID, p core.PersonID) ([]core.ModuleID, error) {
	docs, err := findAll[tabPinDoc](ctx, st.s.c(colTabPins),
		bson.D{{Key: "account_id", Value: string(a)}, {Key: "person_id", Value: string(p)}}, kv("module_id", 1))
	if err != nil {
		return nil, err
	}
	out := make([]core.ModuleID, len(docs))
	for i, d := range docs {
		out[i] = core.ModuleID(d.ModuleID)
	}
	slices.Sort(out)
	return out, nil
}

func (st tabPinStore) Set(ctx context.Context, a core.AccountID, p core.PersonID, m core.ModuleID,
	pinned bool) error {
	key := tabPinKey(a, p, m)
	if !pinned {
		return st.s.c(colTabPins).deleteMany(ctx, idIs(key))
	}
	return st.s.c(colTabPins).upsert(ctx, key, tabPinDoc{ID: key, AccountID: string(a), PersonID: string(p),
		ModuleID: string(m)})
}

func (st tabPinStore) DeleteModule(ctx context.Context, m core.ModuleID) error {
	return st.s.c(colTabPins).deleteMany(ctx, kv("module_id", string(m)))
}
