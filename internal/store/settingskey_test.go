package store

import (
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const testToken = "123456:AAtest-token_value"

// TestSettingsKeyIsMadeOnce: the first start makes settings.key, 0600, one PEM block of 32 bytes; the next
// start reads the same key, so a value sealed before still opens.
func TestSettingsKeyIsMadeOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	k1, err := LoadSettingsKey(dir, zap.NewNop())
	require.NoError(t, err)
	path := filepath.Join(dir, SettingsKeyFile)
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	b, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temp dir
	require.NoError(t, err)
	block, _ := pem.Decode(b)
	require.NotNil(t, block)
	assert.Equal(t, "HUB SETTINGS KEY", block.Type)
	assert.Len(t, block.Bytes, 32)

	sealed, err := k1.seal(testToken)
	require.NoError(t, err)
	k2, err := LoadSettingsKey(dir, zap.NewNop())
	require.NoError(t, err)
	got, err := k2.open(sealed)
	require.NoError(t, err)
	assert.Equal(t, testToken, got)
	after, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temp dir
	require.NoError(t, err)
	assert.Equal(t, b, after, "an existing key is never replaced")
}

// TestBrokenSettingsKeyStopsTheStart: a key file that is not one PEM block of 32 bytes is an error, and stays as it
// is; a file readable by others is set back to 0600 with a warning.
func TestBrokenSettingsKeyStopsTheStart(t *testing.T) {
	for name, content := range map[string][]byte{
		"not PEM":    []byte("hello"),
		"short key":  pem.EncodeToMemory(&pem.Block{Type: "HUB SETTINGS KEY", Bytes: make([]byte, 16)}),
		"other type": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: make([]byte, 32)}),
		"two blocks": append(pem.EncodeToMemory(&pem.Block{Type: "HUB SETTINGS KEY", Bytes: make([]byte, 32)}),
			pem.EncodeToMemory(&pem.Block{Type: "HUB SETTINGS KEY", Bytes: make([]byte, 32)})...),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, SettingsKeyFile)
			require.NoError(t, os.WriteFile(path, content, 0o600))
			_, err := LoadSettingsKey(dir, zap.NewNop())
			require.Error(t, err)
			after, _ := os.ReadFile(path) //nolint:gosec // G304: the test's own temp dir
			assert.Equal(t, content, after)
		})
	}

	dir := t.TempDir()
	_, err := LoadSettingsKey(dir, zap.NewNop())
	require.NoError(t, err)
	path := filepath.Join(dir, SettingsKeyFile)
	require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // G302: the test opens it up on purpose
	core, logs := observer.New(zap.WarnLevel)
	_, err = LoadSettingsKey(dir, zap.New(core))
	require.NoError(t, err)
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	assert.Equal(t, 1, logs.Len())
}

// TestSealedToken: a sealed value never shows the token, differs every time, opens with its key only and not once
// changed.
func TestSealedToken(t *testing.T) {
	k, err := NewSettingsKey(make([]byte, 32))
	require.NoError(t, err)
	a, err := k.seal(testToken)
	require.NoError(t, err)
	b, err := k.seal(testToken)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(a, "v1."))
	assert.NotContains(t, a, testToken)
	assert.NotContains(t, a, "AAtest")
	assert.NotEqual(t, a, b, "a fresh nonce every time")
	got, err := k.open(a)
	require.NoError(t, err)
	assert.Equal(t, testToken, got)

	other := make([]byte, 32)
	other[0] = 1
	k2, err := NewSettingsKey(other)
	require.NoError(t, err)
	_, err = k2.open(a)
	require.Error(t, err)

	i, c := len(a)/2, "A"
	if a[i] == 'A' {
		c = "B"
	}
	_, err = k.open(a[:i] + c + a[i+1:])
	require.Error(t, err)
	_, err = k.open(testToken)
	require.Error(t, err)
	_, err = k.open("v1.!!")
	require.Error(t, err)

	_, err = NewSettingsKey(make([]byte, 16))
	require.Error(t, err)
}
