package store

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
)

type personEraseDoc struct {
	Person    string     `bson:"_id"`
	Account   string     `bson:"account_id"`
	Reason    string     `bson:"reason"`
	Done      []string   `bson:"done,omitempty"`
	Attempts  int        `bson:"attempts"`
	NextAt    time.Time  `bson:"next_at"`
	LastError string     `bson:"last_error,omitempty"`
	CreatedAt time.Time  `bson:"created_at"`
	Finished  *time.Time `bson:"finished_at"` // null while unfinished: ListDue filters on it
}

func (d personEraseDoc) toCore() core.PersonErase {
	var done []core.ModuleID
	for _, m := range d.Done {
		done = append(done, core.ModuleID(m))
	}
	return core.PersonErase{
		Person: core.PersonID(d.Person), Account: core.AccountID(d.Account), Reason: d.Reason, Done: done,
		Attempts: d.Attempts, NextAt: utc(d.NextAt), LastError: d.LastError, CreatedAt: utc(d.CreatedAt),
		Finished: optTime(d.Finished),
	}
}

type personEraseStore struct{ s *Store }

// Put inserts the erase or replaces the one of the same person.
func (p personEraseStore) Put(ctx context.Context, e core.PersonErase) error {
	var done []string
	for _, m := range e.Done {
		done = append(done, string(m))
	}
	return p.s.c(colPersonErases).upsert(ctx, string(e.Person), personEraseDoc{
		Person: string(e.Person), Account: string(e.Account), Reason: e.Reason, Done: done, Attempts: e.Attempts,
		NextAt: e.NextAt, LastError: e.LastError, CreatedAt: e.CreatedAt, Finished: optTime(e.Finished),
	})
}

func (p personEraseStore) Get(ctx context.Context, id core.PersonID) (core.PersonErase, error) {
	d, err := findOne[personEraseDoc](ctx, p.s.c(colPersonErases), idIs(string(id)))
	if err != nil {
		return core.PersonErase{}, err
	}
	return d.toCore(), nil
}

func (p personEraseStore) ListDue(ctx context.Context, now time.Time, limit int) ([]core.PersonErase, error) {
	c := p.s.c(colPersonErases)
	filter := bson.D{{Key: "finished_at", Value: nil}, {Key: "next_at", Value: bson.D{{Key: "$lte", Value: now}}}}
	cur, err := c.c.Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "next_at", Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, c.wrap("list", err)
	}
	var docs []personEraseDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, c.wrap("list", err)
	}
	out := make([]core.PersonErase, len(docs))
	for i, d := range docs {
		out[i] = d.toCore()
	}
	return out, nil
}

func (p personEraseStore) Delete(ctx context.Context, id core.PersonID) error {
	return p.s.c(colPersonErases).deleteMany(ctx, idIs(string(id)))
}

// personStore is the gatekeeper's person store with the hub's hook on Delete: the person removed is queued for
// erasing from the modules of their account (core.PersonErase, reason removed), in the delete's transaction, so a
// removal is never lost and never queued without happening.
type personStore struct {
	core.PersonStore
	s *Store
}

// Delete removes the person (with the gatekeeper's and the hub's cascades) and queues their erase.
func (p personStore) Delete(ctx context.Context, id core.PersonID) error {
	return p.s.Tx(ctx, func(ctx context.Context) error {
		person, err := p.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := p.PersonStore.Delete(ctx, id); err != nil {
			return err
		}
		return p.s.PersonErases().Put(ctx, core.PersonErase{Person: id, Account: person.AccountID,
			Reason: core.EraseRemoved, CreatedAt: time.Now().UTC()})
	})
}
