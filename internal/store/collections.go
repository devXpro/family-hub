package store

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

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
		// tab_pins is made the same way, on a database that lacks it.
		colTabPins: {asc("account_id"), asc("person_id"), asc("module_id")},
		// bundle_choices is made the same way, on a database that lacks it: one document per person.
		colBundleChoices: {
			{Keys: bson.D{{Key: "account_id", Value: 1}, {Key: "person_id", Value: 1}},
				Options: options.Index().SetUnique(true)},
			asc("person_id"),
		},
		// The notification service's (notify.go), also made on a database that lacks them.
		colNotifyDevices: {asc("account_id"), asc("person_id"), asc("voip_token"), asc("alert_token"), asc("fcm_token"),
			// A person's devices hold distinct slots, so parallel registrations cannot pass the limit.
			{Keys: bson.D{{Key: "person_id", Value: 1}, {Key: "slot", Value: 1}}, Options: options.Index().
				SetUnique(true).SetPartialFilterExpression(bson.D{{Key: "slot", Value: bson.D{{Key: "$exists", Value: true}}}})}},
		colNotifySwitches: {asc("account_id"), asc("person_id"), asc("module_id")},
		colNotifyItems: {
			{Keys: bson.D{{Key: "module_id", Value: 1}, {Key: "item_id", Value: 1}},
				Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "state", Value: 1}, {Key: "next_at", Value: 1}}},
			{Keys: bson.D{{Key: "result_pending", Value: 1}, {Key: "result_next_at", Value: 1}}},
			// Per module: the due items, the open ones and the due results, so no module waits behind another.
			{Keys: bson.D{{Key: "module_id", Value: 1}, {Key: "state", Value: 1}, {Key: "next_at", Value: 1}}},
			{Keys: bson.D{{Key: "module_id", Value: 1}, {Key: "result_pending", Value: 1},
				{Key: "result_next_at", Value: 1}}},
			asc("account_id"), asc("person_id"), asc("caps_until"),
			{Keys: bson.D{{Key: "forget_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
		},
		// The live sessions (live.go), made on a database that lacks them: the open ones of a module and of a
		// person, and the expiry.
		colLiveSessions: {
			{Keys: bson.D{{Key: "module_id", Value: 1}, {Key: "person_id", Value: 1}, {Key: "expires_at", Value: 1}}},
			asc("account_id"), asc("person_id"),
			{Keys: bson.D{{Key: "expires_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
			// A module's request makes one session at most (live.create is idempotent by the request's id).
			{Keys: bson.D{{Key: "module_id", Value: 1}, {Key: "request_id", Value: 1}}, Options: options.Index().
				SetUnique(true).SetPartialFilterExpression(bson.D{{Key: "request_id", Value: bson.D{{Key: "$exists", Value: true}}}})},
		},
		// The tunnels' (tunnels.go), made on a database that lacks it: one document per tunnel.
		colTunnels: {asc("account_id")},
		// The workers' (workers.go), also made on a database that lacks them.
		colWorkers:      {asc("module_id"), asc("account_id"), asc("person_id")},
		colWorkerLimits: {asc("module_id")},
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
