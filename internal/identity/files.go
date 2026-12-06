package identity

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

const (
	dirMode     os.FileMode = 0o700
	privateMode os.FileMode = 0o600
	// publicMode lets every module read identity.jwks: each runs as its image's own numeric user.
	publicMode os.FileMode = 0o644
)

// loadOrCreate reads the private key at path or, when the file does not exist, generates one and writes it.
func loadOrCreate(path string, log *zap.Logger) (ed25519.PrivateKey, bool, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the hub's own keys directory
	if errors.Is(err, fs.ErrNotExist) {
		_, key, gerr := ed25519.GenerateKey(rand.Reader)
		if gerr != nil {
			return nil, false, fmt.Errorf("identity: generate %s: %w", filepath.Base(path), gerr)
		}
		if werr := writeKeyFile(path, key); werr != nil {
			return nil, false, werr
		}
		return key, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("identity: %w", err)
	}
	key, err := parseKey(b)
	if err != nil {
		return nil, false, fmt.Errorf("identity: %s: %w", path, err)
	}
	if err := tightenMode(path, log); err != nil {
		return nil, false, err
	}
	return key, false, nil
}

// parseKey reads one PKCS#8 PEM block holding an Ed25519 private key.
func parseKey(b []byte) (ed25519.PrivateKey, error) {
	block, rest := pem.Decode(b)
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) > 0 {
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

// publicPEM encodes pub as PKIX PEM ("PUBLIC KEY"), the form jwt.ParseEdPublicKeyFromPEM reads.
func publicPEM(pub ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("identity: encode a public key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// writeKeyFile writes key to path as PKCS#8 PEM with mode 0600, atomically: a temporary file in the same directory,
// then a rename. Only the hub reads its private keys, so a new inode is fine here.
func writeKeyFile(path string, key ed25519.PrivateKey) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("identity: encode %s: %w", filepath.Base(path), err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	tmp := f.Name()
	if err := writeAndClose(f, data, privateMode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("identity: %w", err)
	}
	syncDir(dir)
	return nil
}

// writeInPlace gives the public file at path the content data and mode 0644 without replacing its inode: a
// single-file bind mount of identity.jwks keeps showing the inode it was made with, so a replaced file would stay
// invisible to it. An equal file is left alone, so a module watching it sees no change. A reader may catch
// the file half written; it keeps its previous keys and reads again later.
func writeInPlace(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) { //nolint:gosec // G304: the keys directory
		return ensureMode(path, publicMode)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, publicMode) //nolint:gosec // G302,G304: public keys
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	if err := writeAndClose(f, data, publicMode); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// writeAndClose sets the mode of f, writes data, syncs and closes it.
func writeAndClose(f *os.File, data []byte, mode os.FileMode) error {
	err := f.Chmod(mode)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("identity: write %s: %w", filepath.Base(f.Name()), err)
	}
	return nil
}

// ensureMode gives path exactly mode.
func ensureMode(path string, mode os.FileMode) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	if fi.Mode().Perm() == mode {
		return nil
	}
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	return nil
}

// tightenMode takes group and other access away from a private key file and says so in the log.
func tightenMode(path string, log *zap.Logger) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	if fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, privateMode); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	log.Warn("key file was readable by others; mode set to 0600",
		zap.String("file", filepath.Base(path)), zap.String("was", fi.Mode().Perm().String()))
	return nil
}

// syncDir makes a new directory entry durable where the platform allows it; an error only costs durability.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // G304: the keys directory
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
