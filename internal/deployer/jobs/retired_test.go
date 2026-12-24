package jobs

// A version recorded while its manifest had a field the contract retired later (namespace) keeps working: state.json
// with the field loads, the boot rebuilds the version's missing image from its commit, whose hub-module.yaml still has
// the field, a rollback swaps the previous version back in, and the next save leaves the field out. A new version with
// the field is refused, with what to do.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// helloManifest is the manifest of manifestYAML("hello").
func helloManifest() contract.Manifest {
	return contract.Manifest{Contract: 1, ID: "hello", Name: "Hello", Description: "A test module.", Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "note_list", Title: "List notes", Access: contract.AccessRead}}}
}

// writeRetiredState writes state.json as a deployer of the earlier contract left it: hello runs c1 and ran c3 before,
// both recorded with namespace in their manifests.
func writeRetiredState(t *testing.T, path string) {
	t.Helper()
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	v := func(commit string) version {
		return version{Repo: "github.com/example/hello", Commit: commit, Manifest: helloManifest(), DeployedAt: at}
	}
	prev := v(c3)
	st := newState()
	st.Modules["hello"] = &record{ID: "hello", Desired: core.ModuleRunning, State: core.ModuleRunning, Since: at,
		Current: v(c1), Previous: &prev}
	require.NoError(t, st.save(path))
	data, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	rec := doc["modules"].(map[string]any)["hello"].(map[string]any)
	for _, k := range []string{"current", "previous"} {
		rec[k].(map[string]any)["manifest"].(map[string]any)["namespace"] = "notes"
	}
	data, err = json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

func TestStateDropsTheRetiredNamespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeRetiredState(t, path)
	s, err := loadState(path)
	require.NoError(t, err)
	assert.Equal(t, helloManifest(), s.Modules["hello"].Current.Manifest)
	assert.Equal(t, helloManifest(), s.Modules["hello"].Previous.Manifest)
	require.NoError(t, s.save(path))
	data, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary file
	require.NoError(t, err)
	assert.NotContains(t, string(data), "namespace", "the next save leaves it out")

	// Only the retired field is let through: the rest stays as strict as before.
	for name, body := range map[string]string{
		"unknown manifest field": `"manifest":{"id":"hello","bogus":true}`,
		"unknown version field":  `"manifest":{"id":"hello"},"bogus":true`,
		"bad manifest":           `"manifest":{"id":"hello","namespace":"notes","tools":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			state := `{"version":2,"modules":{"hello":{"id":"hello","current":{"commit":"` + c1 + `",` + body + `}}}}`
			require.NoError(t, os.WriteFile(path, []byte(state), 0o600))
			_, err := loadState(path)
			require.Error(t, err)
		})
	}
}

func TestRetiredNamespaceKeepsRecordedVersionsWorking(t *testing.T) {
	h := newHarness(t)
	h.fetch.files = map[string]string{contract.ManifestFile: manifestYAML("hello") + "namespace: notes\n"}
	writeRetiredState(t, h.config().StateFile)
	r := h.open() // no image on this server: the boot rebuilds it from the recorded commit

	j := h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c1, h.rt.Running("hello"))
	assert.Equal(t, []string{c1}, h.fetch.fetched, "rebuilt from the recorded commit")
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, helloManifest(), info.Manifest, "what the hub is told has no namespace")

	h.builder.mu.Lock()
	h.builder.images = nil // the previous version's image is gone too: the rollback rebuilds it
	h.builder.mu.Unlock()
	j = h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c3, h.rt.Running("hello"))
	assert.Equal(t, []string{c1, c3}, h.fetch.fetched, "rebuilt from the previous commit")
	data, err := os.ReadFile(h.config().StateFile)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "namespace")

	j = h.run(r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c2}))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.LogTail, "namespace is no longer a field of the contract; remove it")
	assert.Equal(t, c3, h.rt.Running("hello"), "the running version stays")
}
