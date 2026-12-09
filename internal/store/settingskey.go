package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"
)

// SettingsKeyFile seals the secrets of the hub's settings at rest: the alerts' Telegram bot token in hub_settings,
// and the seal keys of the people's devices in notify_devices. It lives in the hub's keys directory (data/hub/keys of
// the stack) and is made on the first start: 32 random bytes in one PEM block, mode 0600. Like the other key files, a
// file that exists but cannot be read as such stops the start; the hub never replaces it on its own. Losing it loses
// only the bot token and the devices' seal keys: the hub makes a new key, the stored token reads as not set, and the
// superadmin enters it again; a device whose key does not open gets no pushes until the app registers it again.
const SettingsKeyFile = "settings.key"

const (
	settingsKeyBytes = 32
	settingsKeyPEM   = "HUB SETTINGS KEY"
	settingsKeyMode  = 0o600
	settingsDirMode  = 0o700
	// sealedPrefix starts every sealed value: the format version, then base64url(nonce ‖ ciphertext).
	sealedPrefix = "v1."
	// sealedAAD binds a sealed value to the one field it was sealed for.
	sealedAAD = "family-hub hub_settings telegram bot_token v1"
)

// SettingsKey seals and opens the secrets of the hub's settings: AES-256-GCM with a random nonce per value.
type SettingsKey struct{ aead cipher.AEAD }

// NewSettingsKey returns the SettingsKey of 32 key bytes.
func NewSettingsKey(key []byte) (*SettingsKey, error) {
	if len(key) != settingsKeyBytes {
		return nil, fmt.Errorf("store: a settings key has %d bytes, want %d", len(key), settingsKeyBytes)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: settings key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("store: settings key: %w", err)
	}
	return &SettingsKey{aead: aead}, nil
}

// seal returns plain sealed: sealedPrefix, then base64url of the nonce and the ciphertext.
func (k *SettingsKey) seal(plain string) (string, error) { return k.sealFor(sealedAAD, plain) }

// open returns the plain value of sealed; a value of another key, or a changed one, is an error.
func (k *SettingsKey) open(sealed string) (string, error) { return k.openFor(sealedAAD, sealed) }

// sealFor is seal bound to the associated data aad, which names the one field the value is sealed for.
func (k *SettingsKey) sealFor(aad, plain string) (string, error) {
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("store: seal: %w", err)
	}
	out := k.aead.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return sealedPrefix + base64.RawURLEncoding.EncodeToString(out), nil
}

// openFor is open of a value sealed by sealFor with aad.
func (k *SettingsKey) openFor(aad, sealed string) (string, error) {
	raw, ok := strings.CutPrefix(sealed, sealedPrefix)
	if !ok {
		return "", errors.New("store: not a sealed value")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) < k.aead.NonceSize()+k.aead.Overhead() {
		return "", errors.New("store: not a sealed value")
	}
	n := k.aead.NonceSize()
	plain, err := k.aead.Open(nil, b[:n], b[n:], []byte(aad))
	if err != nil {
		return "", errors.New("store: the sealed value does not open with this key")
	}
	return string(plain), nil
}

// LoadSettingsKey reads SettingsKeyFile from the keys directory dir or, when there is none, makes one and writes it.
func LoadSettingsKey(dir string, log *zap.Logger) (*SettingsKey, error) {
	if dir == "" {
		return nil, errors.New("store: the keys directory is not set")
	}
	if log == nil {
		log = zap.NewNop()
	}
	path := filepath.Join(dir, SettingsKeyFile)
	b, err := os.ReadFile(path) //nolint:gosec // G304: the hub's own keys directory
	if errors.Is(err, fs.ErrNotExist) {
		key := make([]byte, settingsKeyBytes)
		_, _ = rand.Read(key) // crypto/rand.Read never returns an error since Go 1.24
		if err := writeSettingsKey(dir, path, key); err != nil {
			return nil, err
		}
		log.Info("settings key made", zap.String("file", SettingsKeyFile))
		return NewSettingsKey(key)
	}
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	key, err := parseSettingsKey(b)
	if err != nil {
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}
	if err := tightenSettingsKey(path, log); err != nil {
		return nil, err
	}
	return NewSettingsKey(key)
}

// parseSettingsKey reads one PEM block of settingsKeyPEM holding exactly 32 bytes.
func parseSettingsKey(b []byte) ([]byte, error) {
	block, rest := pem.Decode(b)
	if block == nil || block.Type != settingsKeyPEM || len(block.Headers) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("not a single %q PEM block", settingsKeyPEM)
	}
	if len(block.Bytes) != settingsKeyBytes {
		return nil, fmt.Errorf("%d bytes, want %d", len(block.Bytes), settingsKeyBytes)
	}
	return block.Bytes, nil
}

// writeSettingsKey writes key to path with mode 0600, atomically: a temporary file in the same directory, then a
// rename.
func writeSettingsKey(dir, path string, key []byte) error {
	if err := os.MkdirAll(dir, settingsDirMode); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	f, err := os.CreateTemp(dir, "."+SettingsKeyFile+".*")
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	tmp := f.Name()
	err = f.Chmod(settingsKeyMode)
	if err == nil {
		_, err = f.Write(pem.EncodeToMemory(&pem.Block{Type: settingsKeyPEM, Bytes: key}))
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: write %s: %w", SettingsKeyFile, err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: the hub's own keys directory
		_ = d.Sync() // only durability is lost if this fails
		_ = d.Close()
	}
	return nil
}

// tightenSettingsKey sets an opened-up key file back to 0600, with a warning.
func tightenSettingsKey(path string, log *zap.Logger) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if st.Mode().Perm() == settingsKeyMode {
		return nil
	}
	if err := os.Chmod(path, settingsKeyMode); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	log.Warn("settings key file was readable by others; mode set to 0600", zap.String("file", SettingsKeyFile),
		zap.String("was", st.Mode().Perm().String()))
	return nil
}
