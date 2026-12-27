package store

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/core"
)

// cascade deletes the hub's rows of a person or an account the gatekeeper deletes. mongostore runs it inside the
// delete's transaction (ctx carries it): DeletePerson for every person of a deleted account, then DeleteAccount. It
// writes nothing but the database, so the driver may run it again on a transient error.
type cascade struct {
	db *mongo.Database
}

var _ gkstore.Cascade = cascade{}

func (c cascade) col(name string) col { return col{c: c.db.Collection(name)} }

// DeletePerson deletes the person's person setups, tab pins, bundle choice, live sessions, workers and their devices
// and switches of the notification service, takes the person off the tunnels they changed last (tunnels.updated_by),
// and pulls the person from every module's access list (account_modules.access_people). A removed person's erase from
// the modules (person_erases) must outlive them: People().Delete queues it in the same transaction; their
// notifications still open end at its first round (notify.Service.ErasePerson).
func (c cascade) DeletePerson(ctx context.Context, p core.PersonID) error {
	for _, name := range []string{colPersonSetups, colTabPins, colBundleChoices, colNotifyDevices, colNotifySwitches,
		colLiveSessions} {
		if err := c.col(name).deleteMany(ctx, kv("person_id", string(p))); err != nil {
			return err
		}
	}
	// The records of the person's workers go too; the workers' reconcile removes what of them still runs.
	if err := c.col(colWorkers).deleteMany(ctx, kv("person_id", string(p))); err != nil {
		return err
	}
	// A tunnel names who changed it last only while that person is there.
	if err := c.col(colTunnels).updateMany(ctx, kv("updated_by", string(p)),
		bson.D{{Key: "$unset", Value: kv("updated_by", "")}}); err != nil {
		return err
	}
	return c.col(colAccountModules).updateMany(ctx, kv("access_people", string(p)),
		bson.D{{Key: "$pull", Value: kv("access_people", string(p))}})
}

// DeleteAccount removes the account's module switches, person erases, module alerts, person setups, tab pins, bundle
// choices, live sessions and everything of it in the notification service (the modules erased the whole account
// before), and pulls the account from the visibility lists of the modules.
func (c cascade) DeleteAccount(ctx context.Context, a core.AccountID) error {
	for _, name := range []string{colAccountModules, colPersonErases, colModuleAlerts, colPersonSetups,
		colTabPins, colBundleChoices, colNotifyDevices, colNotifySwitches, colNotifyItems, colLiveSessions} {
		if err := c.col(name).deleteMany(ctx, kv("account_id", string(a))); err != nil {
			return err
		}
	}
	// The family's tunnel (tunnels.go) goes too, its sealed profile with it.
	if err := c.col(colTunnels).deleteMany(ctx, kv("account_id", string(a))); err != nil {
		return err
	}
	// The records of the account's workers go too; the workers' reconcile removes what of them still runs.
	if err := c.col(colWorkers).deleteMany(ctx, kv("account_id", string(a))); err != nil {
		return err
	}
	return c.col(colModules).updateMany(ctx, kv("visibility.accounts", string(a)),
		bson.D{{Key: "$pull", Value: kv("visibility.accounts", string(a))}})
}
