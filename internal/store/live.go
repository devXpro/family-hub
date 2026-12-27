package store

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/live"
)

// colLiveSessions holds the live sessions (internal/live, docs/CONTRACT.md "Live sessions"): small documents that
// Mongo deletes once their expires_at has passed (a TTL index; the relay checks expires_at itself, as the TTL monitor
// runs about once a minute). Deleting an account or a person deletes their sessions (cascade).
const colLiveSessions = "live_sessions"

// Live returns the live sessions' store (live.Store).
func (s *Store) Live() live.Store { return liveStore{s} }

type liveStore struct{ s *Store }

var _ live.Store = liveStore{}

type liveSessionDoc struct {
	ID      string `bson:"_id"`
	Module  string `bson:"module_id"`
	Account string `bson:"account_id"`
	Person  string `bson:"person_id"`
	Title   string `bson:"title,omitempty"`
	// Request is the module's request id that made the session; unique per module where it is set.
	Request   string    `bson:"request_id,omitempty"`
	CreatedAt time.Time `bson:"created_at"`
	ExpiresAt time.Time `bson:"expires_at"`
}

func (d liveSessionDoc) toSession() live.Session {
	return live.Session{ID: d.ID, Module: core.ModuleID(d.Module), Account: core.AccountID(d.Account),
		Person: core.PersonID(d.Person), Title: d.Title, Request: d.Request, CreatedAt: utc(d.CreatedAt),
		ExpiresAt: utc(d.ExpiresAt)}
}

func (l liveStore) InsertSession(ctx context.Context, x live.Session) error {
	c := l.s.c(colLiveSessions)
	doc := liveSessionDoc{ID: x.ID, Module: string(x.Module), Account: string(x.Account), Person: string(x.Person),
		Title: x.Title, Request: x.Request, CreatedAt: utc(x.CreatedAt), ExpiresAt: utc(x.ExpiresAt)}
	if _, err := c.c.InsertOne(ctx, doc); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return c.wrap("insert", core.ErrConflict)
		}
		return c.wrap("insert", err)
	}
	return nil
}

func (l liveStore) GetSession(ctx context.Context, id string) (live.Session, error) {
	d, err := findOne[liveSessionDoc](ctx, l.s.c(colLiveSessions), idIs(id))
	if err != nil {
		return live.Session{}, err
	}
	return d.toSession(), nil
}

func (l liveStore) FindSessionByRequest(ctx context.Context, m core.ModuleID, request string) (live.Session, error) {
	if request == "" {
		return live.Session{}, l.s.c(colLiveSessions).notFound("get")
	}
	d, err := findOne[liveSessionDoc](ctx, l.s.c(colLiveSessions), bson.D{{Key: "module_id", Value: string(m)},
		{Key: "request_id", Value: request}})
	if err != nil {
		return live.Session{}, err
	}
	return d.toSession(), nil
}

func (l liveStore) DeleteSession(ctx context.Context, m core.ModuleID, id string) error {
	return l.s.c(colLiveSessions).deleteMany(ctx, bson.D{{Key: "_id", Value: id}, {Key: "module_id", Value: string(m)}})
}

func (l liveStore) CountSessions(ctx context.Context, m core.ModuleID, p core.PersonID, now time.Time) (int, error) {
	c := l.s.c(colLiveSessions)
	filter := bson.D{{Key: "module_id", Value: string(m)}}
	if p != "" {
		filter = append(filter, bson.E{Key: "person_id", Value: string(p)})
	}
	filter = append(filter, bson.E{Key: "expires_at", Value: bson.D{{Key: "$gt", Value: utc(now)}}})
	n, err := c.c.CountDocuments(ctx, filter)
	if err != nil {
		return 0, c.wrap("count", err)
	}
	return int(n), nil
}

func (l liveStore) DeletePersonSessions(ctx context.Context, a core.AccountID, p core.PersonID) error {
	return l.s.c(colLiveSessions).deleteMany(ctx, bson.D{{Key: "account_id", Value: string(a)},
		{Key: "person_id", Value: string(p)}})
}
