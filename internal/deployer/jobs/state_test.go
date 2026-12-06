package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deployer", "state.json")
	s, err := loadState(path)
	require.NoError(t, err)
	assert.Empty(t, s.Modules)

	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	s.Modules["hello"] = &record{
		ID: "hello", Desired: core.ModuleRunning, State: core.ModuleRunning, Since: now,
		Current:  version{Repo: "github.com/example/hello", Commit: c2, Manifest: contract.Manifest{ID: "hello"}, DeployedAt: now},
		Previous: &version{Repo: "github.com/example/hello", Commit: c1, Manifest: contract.Manifest{ID: "hello"}, DeployedAt: now},
	}
	require.NoError(t, s.save(path))
	got, err := loadState(path)
	require.NoError(t, err)
	assert.Equal(t, s, got)

	info := got.Modules["hello"].info()
	assert.Equal(t, c2, info.Commit)
	assert.Equal(t, c1, info.PrevCommit)
}

func TestStateRefusesDamage(t *testing.T) {
	tests := map[string]string{
		"not json":      "{",
		"other version": `{"version":3,"modules":{}}`,
		"unknown field": `{"version":1,"modules":{},"extra":true}`,
		"id mismatch":   `{"version":1,"modules":{"hello":{"id":"school","current":{"commit":"x"}}}}`,
		"bad id":        `{"version":1,"modules":{"../x":{"id":"../x","current":{"commit":"x"}}}}`,
		"no commit":     `{"version":1,"modules":{"hello":{"id":"hello"}}}`,
		"null record":   `{"version":1,"modules":{"hello":null}}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			_, err := loadState(path)
			require.Error(t, err)
		})
	}
}

// A version 1 file (before tombstones) is read and saved as version 2.
func TestStateReadsVersion1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	v1 := `{"version":1,"modules":{"hello":{"id":"hello","desired":"running","state":"running",` +
		`"since":"2026-11-20T12:00:00Z","current":{"repo":"github.com/example/hello","path":"","commit":"` + c1 + `",` +
		`"manifest":{"id":"hello"},"deployed_at":"2026-11-20T12:00:00Z"}}}}`
	require.NoError(t, os.WriteFile(path, []byte(v1), 0o600))
	s, err := loadState(path)
	require.NoError(t, err)
	assert.Equal(t, c1, s.Modules["hello"].Current.Commit)
	assert.Empty(t, s.Kept)
	require.NoError(t, s.save(path))
	data, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	require.NoError(t, err)
	assert.Contains(t, string(data), `"version": 2`)
	_, err = loadState(path)
	require.NoError(t, err)
}

func TestStateKeepsTombstones(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := newState()
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	s.Kept["school"] = &tombstone{Repo: "github.com/example/school-module", Path: "app", Commit: c1, RemovedAt: at}
	require.NoError(t, s.save(path))
	data, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	require.NoError(t, err)
	assert.Contains(t, string(data), `"removed_at": "2026-11-20T12:00:00Z"`)
	got, err := loadState(path)
	require.NoError(t, err)
	assert.Equal(t, s, got)
	assert.Equal(t, "app", got.Kept["school"].Path, "the path stays on record")
	repo, ok := got.binding("school")
	assert.True(t, ok)
	assert.Equal(t, "github.com/example/school-module", repo)
}

func TestStateRefusesDamagedTombstones(t *testing.T) {
	rec := `{"id":"hello","current":{"commit":"x"}}`
	tests := map[string]string{
		"kept in version 1":  `{"version":1,"modules":{},"kept":{"hello":{"repo":"r"}}}`,
		"null tombstone":     `{"version":2,"modules":{},"kept":{"hello":null}}`,
		"bad id":             `{"version":2,"modules":{},"kept":{"../x":{"repo":"r"}}}`,
		"no repo":            `{"version":2,"modules":{},"kept":{"hello":{"commit":"x"}}}`,
		"record and kept":    `{"version":2,"modules":{"hello":` + rec + `},"kept":{"hello":{"repo":"r"}}}`,
		"unknown kept field": `{"version":2,"modules":{},"kept":{"hello":{"repo":"r","x":1}}}`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			_, err := loadState(path)
			require.Error(t, err)
		})
	}
}
