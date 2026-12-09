package notify

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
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
// and never replaces a file that exists: one that cannot be read as such stops the start. It is never the key the hub
// signs module identities with. A new key changes nothing at the relay, which keeps no state about hubs.
const RelayKeyFile = "push-relay.key"

// CapKeyFile is the key the call capabilities are made with (an HMAC of the call and the device): 32 random bytes in
// one PEM block, mode 0600, next to RelayKeyFile and made and kept the same way. It is a secret of its own, so that the
// key that identifies the hub to the relay cannot forge a capability (SR1-17). A new one ends only the calls ringing
// at that moment: their devices can no longer answer them.
const CapKeyFile = "call-cap.key"

const (
	keyDirMode  os.FileMode = 0o700
	keyFileMode os.FileMode = 0o600
	capKeyBytes             = 32
	capKeyPEM               = "CALL CAPABILITY KEY"
)

// RelayKey is the hub's keys of pushes: its key for the push relay, and the key of call capabilities.
type RelayKey struct {
	Private ed25519.PrivateKey
	// Cap is the key of the call capabilities (CapKeyFile), unrelated to Private.
	Cap []byte
}

// Public is the key's public half, as the relay knows the hub.
func (k RelayKey) Public() ed25519.PublicKey { return k.Private.Public().(ed25519.PublicKey) }

// Sign signs msg with the key: the sign function of pushrelay.Authorization.
func (k RelayKey) Sign(msg []byte) []byte { return ed25519.Sign(k.Private, msg) }

// LoadRelayKey reads RelayKeyFile and CapKeyFile from the keys directory dir; each that is missing is made and
// written.
func LoadRelayKey(dir string, log *zap.Logger) (RelayKey, error) {
	if dir == "" {
		return RelayKey{}, errors.New("notify: the keys directory is not set")
	}
	if log == nil {
		log = zap.NewNop()
	}
	var k RelayKey
	err := loadKeyFile(dir, RelayKeyFile, log, func() ([]byte, error) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
	}, func(b []byte) (err error) {
		k.Private, err = parseRelayKey(b)
		return err
	})
	if err != nil {
		return RelayKey{}, err
	}
	err = loadKeyFile(dir, CapKeyFile, log, func() ([]byte, error) {
		raw := make([]byte, capKeyBytes)
		_, _ = rand.Read(raw) // crypto/rand.Read never returns an error since Go 1.24
		return pem.EncodeToMemory(&pem.Block{Type: capKeyPEM, Bytes: raw}), nil
	}, func(b []byte) (err error) {
		k.Cap, err = parseCapKey(b)
		return err
	})
	if err != nil {
		return RelayKey{}, err
	}
	return k, nil
}

// loadKeyFile reads the key file name of dir with parse or, when there is none, makes one (generate gives its PEM),
// writes it and parses that. A file that exists is never replaced; one opened up to others is set back to 0600.
func loadKeyFile(dir, name string, log *zap.Logger, generate func() ([]byte, error), parse func([]byte) error) error {
	path := filepath.Join(dir, name)
	b, err := os.ReadFile(path) //nolint:gosec // G304: the hub's own keys directory
	if errors.Is(err, fs.ErrNotExist) {
		if b, err = generate(); err != nil {
			return fmt.Errorf("notify: generate %s: %w", name, err)
		}
		if err := writeKeyFile(dir, name, b); err != nil {
			return err
		}
		log.Info("push key made", zap.String("file", name))
		return parse(b)
	}
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	if err := parse(b); err != nil {
		return fmt.Errorf("notify: %s: %w", path, err)
	}
	return tightenKeyFile(path, name, log)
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

// parseCapKey reads one PEM block of capKeyPEM holding capKeyBytes bytes.
func parseCapKey(b []byte) ([]byte, error) {
	block, rest := pem.Decode(b)
	if block == nil || block.Type != capKeyPEM || len(block.Headers) > 0 || len(bytes.TrimSpace(rest)) > 0 ||
		len(block.Bytes) != capKeyBytes {
		return nil, fmt.Errorf("not a single %s PEM block of %d bytes", capKeyPEM, capKeyBytes)
	}
	return block.Bytes, nil
}

// writeKeyFile writes data to the file name of dir with mode 0600, atomically: a temporary file in the same
// directory, then a rename.
func writeKeyFile(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, keyDirMode); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	f, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	tmp := f.Name()
	err = f.Chmod(keyFileMode)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("notify: write %s: %w", name, err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: the hub's own keys directory
		_ = d.Sync() // only durability is lost if this fails
		_ = d.Close()
	}
	return nil
}

// tightenKeyFile sets an opened-up key file back to 0600, with a warning.
func tightenKeyFile(path, name string, log *zap.Logger) error {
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
	log.Warn("push key file was readable by others; mode set to 0600", zap.String("file", name),
		zap.String("was", st.Mode().Perm().String()))
	return nil
}
