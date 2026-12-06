package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
)

// col is one of the hub's collections with the store's error mapping. Every call runs in the transaction its
// context carries, if any.
type col struct {
	c *mongo.Collection
}

func (c col) name() string { return c.c.Name() }

func (c col) wrap(op string, err error) error {
	return fmt.Errorf("store: %s %s: %w", c.name(), op, err)
}

// notFound is the error for a missing entity of this collection.
func (c col) notFound(op string) error {
	return c.wrap(op, core.ErrNotFound)
}

// upsert inserts doc or replaces the document with the same _id.
func (c col) upsert(ctx context.Context, id, doc any) error {
	_, err := c.c.ReplaceOne(ctx, idIs(id), doc, options.Replace().SetUpsert(true))
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return c.wrap("put", core.ErrConflict)
		}
		return c.wrap("put", err)
	}
	return nil
}

// updateMany applies update to every document matching filter; matching none is fine.
func (c col) updateMany(ctx context.Context, filter, update any) error {
	if _, err := c.c.UpdateMany(ctx, filter, update); err != nil {
		return c.wrap("update many", err)
	}
	return nil
}

// deleteOne deletes the one document matching filter; no match is core.ErrNotFound.
func (c col) deleteOne(ctx context.Context, filter any) error {
	res, err := c.c.DeleteOne(ctx, filter)
	if err != nil {
		return c.wrap("delete", err)
	}
	if res.DeletedCount == 0 {
		return c.notFound("delete")
	}
	return nil
}

// deleteMany deletes every document matching filter.
func (c col) deleteMany(ctx context.Context, filter any) error {
	if _, err := c.c.DeleteMany(ctx, filter); err != nil {
		return c.wrap("delete many", err)
	}
	return nil
}

// findOne decodes the one document matching filter; no match is core.ErrNotFound.
func findOne[D any](ctx context.Context, c col, filter any) (D, error) {
	var d D
	err := c.c.FindOne(ctx, filter).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return d, c.notFound("get")
	}
	if err != nil {
		return d, c.wrap("get", err)
	}
	return d, nil
}

// findAll decodes every document matching filter, in the order of sort (nil: natural).
func findAll[D any](ctx context.Context, c col, filter, sort any) ([]D, error) {
	opts := options.Find()
	if sort != nil {
		opts.SetSort(sort)
	}
	cur, err := c.c.Find(ctx, filter, opts)
	if err != nil {
		return nil, c.wrap("list", err)
	}
	var out []D
	if err := cur.All(ctx, &out); err != nil {
		return nil, c.wrap("list", err)
	}
	return out, nil
}

// idIs builds the filter {_id: id}.
func idIs(id any) bson.D { return kv("_id", id) }

// kv builds the one-field document {key: value}.
func kv(key string, value any) bson.D { return bson.D{{Key: key, Value: value}} }

// utc returns t in UTC.
func utc(t time.Time) time.Time { return t.UTC() }

// optTime returns a UTC copy of t, or nil.
func optTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
