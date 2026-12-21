package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/devXpro/family-hub/internal/core"
)

// bundleChoiceDoc is a document of bundle_choices: ids and a time only. modules and seen are sorted, never null.
type bundleChoiceDoc struct {
	ID        string    `bson:"_id"` // account id + "|" + person id
	AccountID string    `bson:"account_id"`
	PersonID  string    `bson:"person_id"`
	Modules   []string  `bson:"modules"`
	Seen      []string  `bson:"seen"`
	UpdatedAt time.Time `bson:"updated_at"`
}

func bundleKey(a core.AccountID, p core.PersonID) string { return string(a) + "|" + string(p) }

// sortedIDs returns ids as sorted strings without duplicates; never nil, so the document holds an empty array.
func sortedIDs(ids []core.ModuleID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func moduleIDs(ids []string) []core.ModuleID {
	out := make([]core.ModuleID, len(ids))
	for i, id := range ids {
		out[i] = core.ModuleID(id)
	}
	return out
}

type bundleStore struct{ s *Store }

func (st bundleStore) Get(ctx context.Context, a core.AccountID, p core.PersonID) (core.BundleChoice, bool, error) {
	d, err := findOne[bundleChoiceDoc](ctx, st.s.c(colBundleChoices), idIs(bundleKey(a, p)))
	if errors.Is(err, core.ErrNotFound) {
		return core.BundleChoice{}, false, nil
	}
	if err != nil {
		return core.BundleChoice{}, false, err
	}
	return core.BundleChoice{Modules: moduleIDs(d.Modules), Seen: moduleIDs(d.Seen), UpdatedAt: utc(d.UpdatedAt)}, true, nil
}

func (st bundleStore) Put(ctx context.Context, a core.AccountID, p core.PersonID, c core.BundleChoice) error {
	key := bundleKey(a, p)
	return st.s.c(colBundleChoices).upsert(ctx, key, bundleChoiceDoc{ID: key, AccountID: string(a), PersonID: string(p),
		Modules: sortedIDs(c.Modules), Seen: sortedIDs(c.Seen), UpdatedAt: utc(c.UpdatedAt)})
}

func (st bundleStore) DeleteModule(ctx context.Context, m core.ModuleID) error {
	pull := bson.D{{Key: "$pull", Value: bson.D{{Key: "modules", Value: string(m)}, {Key: "seen", Value: string(m)}}}}
	return st.s.c(colBundleChoices).updateMany(ctx,
		bson.D{{Key: "$or", Value: bson.A{kv("modules", string(m)), kv("seen", string(m))}}}, pull)
}
