package contract

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTabIconsSnippet keeps docs/snippets/tab-icons.json, which the web app's and the iPhone app's tests read, equal
// to TabIcons.
func TestTabIconsSnippet(t *testing.T) {
	raw, err := os.ReadFile("../../docs/snippets/tab-icons.json")
	require.NoError(t, err)
	var file struct {
		Icons map[string]TabIcon `json:"icons"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.Equal(t, TabIcons, file.Icons, "docs/snippets/tab-icons.json differs from contract.TabIcons")
}
