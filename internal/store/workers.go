package store

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/workers"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The workers' collections (internal/workers): the hub's record of each worker, which a deleted account or person
// takes along (cascade), and the superadmin's limit of each module's kind of worker, which stays for a module that
// comes back.
const (
	colWorkers      = "workers"
	colWorkerLimits = "worker_limits"
)

// Workers returns the workers' store (workers.Store).
func (s *Store) Workers() workers.Store { return workerStore{s} }

type workerStore struct{ s *Store }

var _ workers.Store = workerStore{}

// workerDoc is a document of workers. It holds the hash of the worker's token, never the token.
type workerDoc struct {
	ID         string     `bson:"_id"`
	ModuleID   string     `bson:"module_id"`
	Kind       string     `bson:"kind"`
	AccountID  string     `bson:"account_id"`
	PersonID   string     `bson:"person_id"`
	TokenHash  []byte     `bson:"token_hash"`
	State      string     `bson:"state"`
	StartedAt  time.Time  `bson:"started_at"`
	ReleasedAt *time.Time `bson:"released_at,omitempty"`
	Reason     string     `bson:"reason,omitempty"`
	// The worker's route: a tunnel's id ("" direct) and its switches.
	Tunnel     string `bson:"tunnel,omitempty"`
	KillSwitch bool   `bson:"kill_switch,omitempty"`
	LAN        bool   `bson:"lan,omitempty"`
	RequestID  string `bson:"request_id,omitempty"` // the module's request that made it
	// HoldUntil is the module's hold (workers.hold), shown to the superadmin.
	HoldUntil *time.Time `bson:"hold_until,omitempty"`
}

func newWorkerDoc(r workers.Record) workerDoc {
	return workerDoc{ID: r.ID, ModuleID: string(r.Module), Kind: r.Kind, AccountID: string(r.Account),
		PersonID: string(r.Person), TokenHash: r.TokenHash, State: r.State, StartedAt: utc(r.StartedAt),
		ReleasedAt: optTime(r.ReleasedAt), Reason: r.Reason, Tunnel: r.Route.Tunnel, KillSwitch: r.Route.KillSwitch,
		LAN: r.Route.LAN, RequestID: r.RequestID, HoldUntil: optTime(r.HoldUntil)}
}

func (d workerDoc) record() workers.Record {
	return workers.Record{ID: d.ID, Module: core.ModuleID(d.ModuleID), Kind: d.Kind, Account: core.AccountID(d.AccountID),
		Person: core.PersonID(d.PersonID), TokenHash: d.TokenHash, State: d.State, StartedAt: utc(d.StartedAt),
		ReleasedAt: optTime(d.ReleasedAt), Reason: d.Reason,
		Route: workers.Route{Tunnel: d.Tunnel, KillSwitch: d.KillSwitch, LAN: d.LAN}, RequestID: d.RequestID,
		HoldUntil: optTime(d.HoldUntil)}
}

// workerLimitDoc is a document of worker_limits, one per (module, kind).
type workerLimitDoc struct {
	ID        string    `bson:"_id"` // module id + "|" + kind
	ModuleID  string    `bson:"module_id"`
	Kind      string    `bson:"kind"`
	Limit     int       `bson:"limit"`
	UpdatedAt time.Time `bson:"updated_at"`
}

func (st workerStore) PutWorker(ctx context.Context, r workers.Record) error {
	return st.s.c(colWorkers).upsert(ctx, r.ID, newWorkerDoc(r))
}

func (st workerStore) GetWorker(ctx context.Context, id string) (workers.Record, error) {
	d, err := findOne[workerDoc](ctx, st.s.c(colWorkers), idIs(id))
	if err != nil {
		return workers.Record{}, err
	}
	return d.record(), nil
}

func (st workerStore) ListWorkers(ctx context.Context) ([]workers.Record, error) {
	docs, err := findAll[workerDoc](ctx, st.s.c(colWorkers), bson.D{}, bson.D{{Key: "started_at", Value: 1},
		{Key: "_id", Value: 1}})
	if err != nil {
		return nil, err
	}
	out := make([]workers.Record, len(docs))
	for i, d := range docs {
		out[i] = d.record()
	}
	return out, nil
}

func (st workerStore) MarkWorkerRunning(ctx context.Context, id string) (bool, error) {
	res, err := st.s.c(colWorkers).c.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "state", Value: contract.WorkerStarting}},
		bson.D{{Key: "$set", Value: kv("state", contract.WorkerRunning)}})
	if err != nil {
		return false, st.s.c(colWorkers).wrap("mark running", err)
	}
	return res.ModifiedCount == 1, nil
}

func (st workerStore) MarkWorkerReleased(ctx context.Context, id string, at time.Time, reason string) (workers.Record, bool, error) {
	c := st.s.c(colWorkers)
	var d workerDoc
	err := c.c.FindOneAndUpdate(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "state", Value: bson.D{{Key: "$ne", Value: contract.WorkerStopping}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "state", Value: contract.WorkerStopping},
			{Key: "released_at", Value: utc(at)}, {Key: "reason", Value: reason}}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&d)
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		if _, err := st.GetWorker(ctx, id); err != nil {
			return workers.Record{}, false, err // gone: core.ErrNotFound
		}
		return workers.Record{}, false, nil // stopping already
	case err != nil:
		return workers.Record{}, false, c.wrap("mark released", err)
	}
	return d.record(), true, nil
}

func (st workerStore) DeleteWorker(ctx context.Context, id string) error {
	return st.s.c(colWorkers).deleteMany(ctx, idIs(id))
}

func (st workerStore) SetWorkerLAN(ctx context.Context, id string, lan bool) error {
	update := bson.D{{Key: "$unset", Value: kv("lan", "")}}
	if lan {
		update = bson.D{{Key: "$set", Value: kv("lan", true)}}
	}
	c := st.s.c(colWorkers)
	if _, err := c.c.UpdateOne(ctx, idIs(id), update); err != nil {
		return c.wrap("set lan", err)
	}
	return nil
}

func (st workerStore) SetWorkerHold(ctx context.Context, id string, m core.ModuleID, until *time.Time) (bool, error) {
	update := bson.D{{Key: "$unset", Value: kv("hold_until", "")}}
	if until != nil {
		update = bson.D{{Key: "$set", Value: kv("hold_until", utc(*until))}}
	}
	c := st.s.c(colWorkers)
	res, err := c.c.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "module_id", Value: string(m)}}, update)
	if err != nil {
		return false, c.wrap("set hold", err)
	}
	return res.MatchedCount == 1, nil
}

func (st workerStore) WorkerLimits(ctx context.Context, m core.ModuleID) (map[string]int, error) {
	docs, err := findAll[workerLimitDoc](ctx, st.s.c(colWorkerLimits), kv("module_id", string(m)), nil)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(docs))
	for _, d := range docs {
		out[d.Kind] = d.Limit
	}
	return out, nil
}

func (st workerStore) SetWorkerLimit(ctx context.Context, m core.ModuleID, kind string, limit int, at time.Time) error {
	key := string(m) + "|" + kind
	return st.s.c(colWorkerLimits).upsert(ctx, key, workerLimitDoc{ID: key, ModuleID: string(m), Kind: kind,
		Limit: limit, UpdatedAt: utc(at)})
}

func (st workerStore) DeleteWorkerLimits(ctx context.Context, m core.ModuleID) error {
	return st.s.c(colWorkerLimits).deleteMany(ctx, kv("module_id", string(m)))
}
