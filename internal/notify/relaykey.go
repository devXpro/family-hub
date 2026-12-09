package notify

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.uber.org/zap"
)

// RelayKeyFile is the hub's own key for the push relay (docs/PUSH.md, "Configuration"): an Ed25519 key in one PKCS#8
// PEM block, mode 0600, in the hub's keys directory (data/hub/keys of the stack). The hub makes it at the first start
// that sends pushes and never replaces a file that exists: one that cannot be read as such stops the start. It is
// never the key the hub signs module identities with. A new key changes nothing at the relay, which keeps no state
// about hubs, but the calls ringing at that moment: their capabilities derive from it (CapKey).
const RelayKeyFile = "push-relay.key"

const (
	keyDirMode  os.FileMode = 0o700
	keyFileMode os.FileMode = 0o600
	// capKeyLabel derives the key of call capabilities from the relay key's seed.
	capKeyLabel = "family hub call capabilities v1"
)

// RelayKey is the hub's key for the push relay.
type RelayKey struct {
	Private ed25519.PrivateKey
}

// Public is the key's public half, as the relay knows the hub.
func (k RelayKey) Public() ed25519.PublicKey { return k.Private.Public().(ed25519.PublicKey) }

// Sign signs msg with the key: the sign function of pushrelay.Authorization.
func (k RelayKey) Sign(msg []byte) []byte { return ed25519.Sign(k.Private, msg) }

// CapKey is the key the call capabilities are derived from: an HMAC of the key's seed under its own label, so that
// a capability can be made again for a push sent again after a restart while only its sha256 is stored.
func (k RelayKey) CapKey() []byte {
	m := hmac.New(sha256.New, k.Private.Seed())
	m.Write([]byte(capKeyLabel))
	return m.Sum(nil)
}

// LoadRelayKey reads RelayKeyFile from the keys directory dir or, when there is none, makes one and writes it.
func LoadRelayKey(dir string, log *zap.Logger) (RelayKey, error) {
	if dir == "" {
		return RelayKey{}, errors.New("notify: the keys directory is not set")
	}
	if log == nil {
		log = zap.NewNop()
	}
	path := filepath.Join(dir, RelayKeyFile)
	b, err := os.ReadFile(path) //nolint:gosec // G304: the hub's own keys directory
	if errors.Is(err, fs.ErrNotExist) {
		_, key, gerr := ed25519.GenerateKey(rand.Reader)
		if gerr != nil {
			return RelayKey{}, fmt.Errorf("notify: generate %s: %w", RelayKeyFile, gerr)
		}
		if err := writeRelayKey(dir, path, key); err != nil {
			return RelayKey{}, err
		}
		log.Info("push relay key made", zap.String("file", RelayKeyFile))
		return RelayKey{Private: key}, nil
	}
	if err != nil {
		return RelayKey{}, fmt.Errorf("notify: %w", err)
	}
	key, err := parseRelayKey(b)
	if err != nil {
		return RelayKey{}, fmt.Errorf("notify: %s: %w", path, err)
	}
	if err := tightenRelayKey(path, log); err != nil {
		return RelayKey{}, err
	}
	return RelayKey{Private: key}, nil
}

// parseRelayKey reads one PKCS#8 PEM block holding an Ed25519 private key.
func parseRelayKey(b []byte) (ed25519.PrivateKey, error) {
	block, rest := pem.Decode(b)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("not a single PKCS#8 PEM block")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse PKCS#8: %w", err)
	}
	ek, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("a %T key, not Ed25519", k)
	}
	return ek, nil
}

// writeRelayKey writes key to path as PKCS#8 PEM with mode 0600, atomically: a temporary file in the same directory,
// then a rename.
func writeRelayKey(dir, path string, key ed25519.PrivateKey) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("notify: encode %s: %w", RelayKeyFile, err)
	}
	if err := os.MkdirAll(dir, keyDirMode); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	f, err := os.CreateTemp(dir, "."+RelayKeyFile+".*")
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	tmp := f.Name()
	err = f.Chmod(keyFileMode)
	if err == nil {
		_, err = f.Write(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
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
		return fmt.Errorf("notify: write %s: %w", RelayKeyFile, err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: the hub's own keys directory
		_ = d.Sync() // only durability is lost if this fails
		_ = d.Close()
	}
	return nil
}

// tightenRelayKey sets an opened-up key file back to 0600, with a warning.
func tightenRelayKey(path string, log *zap.Logger) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	if st.Mode().Perm() == keyFileMode {
		return nil
	}
	if err := os.Chmod(path, keyFileMode); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	log.Warn("push relay key file was readable by others; mode set to 0600", zap.String("file", RelayKeyFile),
		zap.String("was", st.Mode().Perm().String()))
	return nil
}
