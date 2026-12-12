package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/devXpro/family-hub/internal/core"
)

func TestConfigDefaults(t *testing.T) {
	c := Config{URIFile: "/x"}.withDefaults()
	assert.Equal(t, "familyhub", c.Database)
	assert.Equal(t, 10*time.Second, c.ConnectTimeout)
	assert.Equal(t, 30*time.Second, c.OpTimeout)

	kept := Config{Database: "db", ConnectTimeout: time.Second, OpTimeout: 2 * time.Second}.withDefaults()
	assert.Equal(t, Config{Database: "db", ConnectTimeout: time.Second, OpTimeout: 2 * time.Second}, kept)
}

func TestLoadConfig(t *testing.T) {
	t.Run("from the FH_ environment", func(t *testing.T) {
		t.Setenv("FH_MONGO_URI_FILE", "/run/secrets/mongo")
		t.Setenv("FH_MONGO_DATABASE", "other")
		t.Setenv("FH_MONGO_OP_TIMEOUT", "5s")
		c, err := LoadConfig()
		require.NoError(t, err)
		assert.Equal(t, Config{URIFile: "/run/secrets/mongo", Database: "other", ConnectTimeout: 10 * time.Second, OpTimeout: 5 * time.Second}, c)
	})
	t.Run("the URI file is required", func(t *testing.T) {
		t.Setenv("FH_MONGO_URI_FILE", "x") // registers the restore; then really unset it
		require.NoError(t, os.Unsetenv("FH_MONGO_URI_FILE"))
		_, err := LoadConfig()
		assert.Error(t, err)
	})
}

func TestReadURI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{"trims the newline", write("ok", "mongodb://u:p@mongo:27017/?replicaSet=rs0\n"), "mongodb://u:p@mongo:27017/?replicaSet=rs0", false},
		{"empty file", write("empty", " \n"), "", true},
		{"missing file", filepath.Join(dir, "missing"), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readURI(tt.path)
			if tt.wantErr {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "mongodb://", "an error never carries the URI")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRedactURI(t *testing.T) {
	const uri = "mongodb://user:s3cret@mongo:27017" //nolint:gosec // a fake URI that the test must see redacted
	got := redactURI(errors.New("cannot parse "+uri+": bad option"), uri)
	assert.NotContains(t, got.Error(), "s3cret")
	assert.Contains(t, got.Error(), "<uri>")

	plain := errors.New("no uri here")
	assert.Equal(t, plain, redactURI(plain, uri))
}

func TestNewDoesNotLeakURI(t *testing.T) {
	_, err := New("http://user:s3cret@host:27017", Config{}, nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret")
}

// The conversions must be lossless for everything Mongo can hold: UTC times to the millisecond, nil optionals.
func TestDocRoundTrips(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 11, 12, 345_000_000, time.UTC)

	t.Run("module", func(t *testing.T) {
		m := core.Module{ID: "school", Name: "L", Tag: "v1.1.0", Manifest: []byte("{}"), State: core.ModuleRunning,
			DeployedAt: at, UpdatedAt: at, Visibility: core.Visibility{All: true, Accounts: []core.AccountID{"acc_a"}}}
		assert.Equal(t, m, newModuleDoc(m).toCore())
		bare := core.Module{ID: "k", DeployedAt: at, UpdatedAt: at}
		assert.Equal(t, bare, newModuleDoc(bare).toCore(), "no accounts stays nil")
	})
}

// The hub's collections keep the indexes its first migration made, named by the server's defaults, so a live
// database already has them and ensureCollections changes nothing there.
func TestCollections(t *testing.T) {
	names := map[string][]string{}
	for col, indexes := range collections() {
		names[col] = []string{}
		for _, ix := range indexes {
			if col != colNotifyItems && col != colNotifyDevices { // their unique and TTL indexes came later, with them
				require.Nil(t, ix.Options, "%s: no options", col)
			}
			for _, e := range ix.Keys.(bson.D) {
				names[col] = append(names[col], e.Key+"_"+fmt.Sprint(e.Value))
			}
		}
	}
	assert.Equal(t, map[string][]string{
		"modules": {}, "account_modules": {"account_id_1", "module_id_1"}, "person_erases": {"account_id_1", "next_at_1"},
		"module_alerts": {"account_id_1"}, "hub_settings": {},
		"person_setups":   {"account_id_1", "module_id_1", "person_id_1"},
		"tab_pins":        {"account_id_1", "person_id_1", "module_id_1"},
		"notify_devices":  {"account_id_1", "person_id_1", "voip_token_1", "alert_token_1", "fcm_token_1", "person_id_1", "slot_1"},
		"notify_switches": {"account_id_1", "person_id_1", "module_id_1"},
		"notify_items": {"module_id_1", "item_id_1", "state_1", "next_at_1", "result_pending_1", "result_next_at_1",
			"module_id_1", "state_1", "next_at_1", "module_id_1", "result_pending_1", "result_next_at_1",
			"account_id_1", "person_id_1", "caps_until_1", "forget_at_1"},
	}, names)
}
