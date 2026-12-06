package contract

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHelloVendorIsFresh fails when examples/hello vendors an old copy of this package or of pkg/conformance.
// Fix it with `go -C examples/hello mod vendor`.
func TestHelloVendorIsFresh(t *testing.T) {
	vendor := filepath.Join("..", "..", "examples", "hello", "vendor", "github.com", "devXpro", "family-hub", "pkg")
	if _, err := os.Stat(vendor); os.IsNotExist(err) {
		t.Skip("examples/hello is not vendored")
	}
	for _, pkg := range []string{"contract", "conformance"} {
		src, vend := filepath.Join("..", pkg), filepath.Join(vendor, pkg)
		want, got := goFiles(t, src), goFiles(t, vend)
		require.Equal(t, want, got, "%s: the vendored file list is stale; run go -C examples/hello mod vendor", pkg)
		for _, name := range want {
			a, err := os.ReadFile(filepath.Join(src, name)) //nolint:gosec // G304: files of this repo
			require.NoError(t, err)
			b, err := os.ReadFile(filepath.Join(vend, name)) //nolint:gosec // G304: files of this repo
			require.NoError(t, err)
			assert.Equal(t, string(a), string(b), "%s/%s is stale in examples/hello/vendor; run go -C examples/hello mod vendor", pkg, name)
		}
	}
}

func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var out []string
	for _, e := range entries {
		if n := e.Name(); !e.IsDir() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}
