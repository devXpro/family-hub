//go:build integration

package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/store"
)

// mongoURI is the throwaway replica set every test of the package shares; each test gets its own database.
var mongoURI string

// TestMain starts one mongo:8.0 container as a single-node replica set rs0, runs the tests, and removes the
// container whatever happens.
func TestMain(m *testing.M) {
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "store integration setup:", err)
		code = 1
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	name := "fh-t11-mongo-" + hex.EncodeToString(suffix)

	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "-p", "127.0.0.1::27017", //nolint:gosec // test helper, the name is generated here
		"mongo:8.0", "--replSet", "rs0", "--bind_ip", "0.0.0.0").CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("docker run: %w: %s", err, out)
	}
	defer func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() }() //nolint:gosec // test helper

	out, err = exec.Command("docker", "port", name, "27017/tcp").Output() //nolint:gosec // test helper
	if err != nil {
		return 0, fmt.Errorf("docker port: %w", err)
	}
	addr := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]) // "127.0.0.1:49153"
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		return 0, fmt.Errorf("unexpected docker port output %q", out)
	}
	mongoURI = "mongodb://" + addr + "/?directConnection=true"

	if err := initiateReplicaSet(mongoURI); err != nil {
		return 0, err
	}
	return m.Run(), nil
}

// initiateReplicaSet waits for mongod, runs replSetInitiate and waits for the primary.
func initiateReplicaSet(uri string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetServerSelectionTimeout(2 * time.Second))
	if err != nil {
		return err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()

	admin := client.Database("admin")
	cfg := bson.D{{Key: "replSetInitiate", Value: bson.D{
		{Key: "_id", Value: "rs0"},
		{Key: "members", Value: bson.A{bson.D{{Key: "_id", Value: 0}, {Key: "host", Value: "localhost:27017"}}}},
	}}}
	var lastErr error
	for ctx.Err() == nil {
		lastErr = admin.RunCommand(ctx, cfg).Err()
		if lastErr == nil || strings.Contains(lastErr.Error(), "already initialized") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("replSetInitiate: %w", lastErr)
	}
	for ctx.Err() == nil {
		var res struct {
			Primary bool `bson:"isWritablePrimary"`
		}
		if err := admin.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&res); err == nil && res.Primary {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("the replica set never got a primary: %w", ctx.Err())
}

// newStore opens a Store on a fresh database and drops the database when the test ends.
func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, _ := newStoreDB(t)
	return s
}

// newStoreDB is newStore that also returns the database name.
func newStoreDB(t *testing.T) (*store.Store, string) {
	t.Helper()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	cfg := store.Config{Database: "t_" + hex.EncodeToString(b), ConnectTimeout: 10 * time.Second, OpTimeout: 30 * time.Second}
	s, err := store.Open(context.Background(), mongoURI, cfg, zap.NewNop(), store.WithSettingsKey(testSettingsKey(t, 7)))
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = s.Close()
		client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
		if err == nil {
			_ = client.Database(cfg.Database).Drop(context.Background())
			_ = client.Disconnect(context.Background())
		}
	})
	return s, cfg.Database
}

// testSettingsKey is a settings key of 32 bytes b.
func testSettingsKey(t *testing.T, b byte) *store.SettingsKey {
	t.Helper()
	k, err := store.NewSettingsKey(bytes.Repeat([]byte{b}, 32))
	require.NoError(t, err)
	return k
}
