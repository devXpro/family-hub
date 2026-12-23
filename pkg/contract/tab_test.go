package contract

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

var updateIcons = flag.Bool("update-icons", false, "write docs/snippets/tab-icons.json")

const tabIconsPath = "../../docs/snippets/tab-icons.json"

// TestTabIconsSnippet keeps docs/snippets/tab-icons.json, which the web app's and the iPhone app's tests read, equal
// to TabIcons. After a change: go test ./pkg/contract -run TestTabIconsSnippet -update-icons
func TestTabIconsSnippet(t *testing.T) {
	want := struct {
		Comment string             `json:"comment"`
		Icons   map[string]TabIcon `json:"icons"`
	}{
		Comment: "contract.TabIcons (pkg/contract/tab.go): the icon names a module's tab, actions and leads may use, " +
			"with the SF Symbol the iPhone app draws and the lucide icon the web app draws; status: true marks a status " +
			"symbol, drawn bare as a lead; tint is a symbol's own colour (light and dark appearance), drawn as a lead on the " +
			"neutral tile whatever the lead's tone. A test of pkg/contract checks this file against the Go map.",
		Icons: TabIcons,
	}
	wantJSON, err := json.MarshalIndent(want, "", "  ")
	require.NoError(t, err)
	wantJSON = append(wantJSON, '\n')
	if *updateIcons {
		require.NoError(t, os.WriteFile(tabIconsPath, wantJSON, 0o600))
	}
	raw, err := os.ReadFile(tabIconsPath)
	require.NoError(t, err)
	require.Equal(t, string(wantJSON), string(raw), "docs/snippets/tab-icons.json differs from contract.TabIcons")
}
