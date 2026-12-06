package store

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/devXpro/mcp-gatekeeper/store/mongostore"
)

// collections are the hub's own collections and their indexes, as the hub's first migration made them (the server's
// default index names, no options). schema_migrations is the gatekeeper's: its versions 1 and 2 are the ones the hub
// recorded, and the hub keeps no migrations of its own; ensureCollections runs at every start instead, and on a
// database that has them already it changes nothing.
//
// legacy_keys, a collection of an earlier version, is no longer made or read. A database that has it keeps it
// as it is: nothing that runs by itself drops data.
func collections() map[string][]mongo.IndexModel {
	asc := func(field string) mongo.IndexModel { return mongo.IndexModel{Keys: bson.D{{Key: field, Value: 1}}} }
	return map[string][]mongo.IndexModel{
		colModules:        nil,
		colAccountModules: {asc("account_id"), asc("module_id")},
		colPersonErases:   {asc("account_id"), asc("next_at")},
		colModuleAlerts:   {asc("account_id")},
		colHubSettings:    nil,
		// person_setups came after the first migration; ensureCollections makes it on a database that lacks it.
		colPersonSetups: {asc("account_id"), asc("module_id"), asc("person_id")},
	}
}

// ensureCollections creates the hub's collections and their indexes where they are missing. A collection must exist
// before a transaction writes to it.
func ensureCollections(ctx context.Context, db *mongo.Database) error {
	for name, indexes := range collections() {
		if err := mongostore.EnsureCollection(ctx, db, name, indexes...); err != nil {
			return fmt.Errorf("store: %w", err)
		}
	}
	return nil
}
