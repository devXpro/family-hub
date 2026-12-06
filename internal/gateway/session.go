package gateway

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// SessionKeyFile is the HMAC key that binds Mcp-Session-Id to a grant, in the hub's keys directory next to the
// identity keys (data/hub/keys of the stack). It is made on the first start: 32 random bytes in one PEM block, mode
// 0600. Like the identity keys, a file that exists but cannot be read as such stops the start; the hub never
// replaces it on its own. Losing it only ends the open MCP sessions: their ids answer 404, and the assistants start
// new ones (MCP, Streamable HTTP, session management).
const SessionKeyFile = "mcp-session.key"

const (
	sessionKeyBytes = 32
	sessionKeyPEM   = "MCP SESSION KEY"
	// sessionTagLen is the base64url length of the tag before the "." of a wrapped session id: 132 bits.
	sessionTagLen    = 22
	sessionKeyMode   = 0o600
	sessionDirMode   = 0o700
	sessionTagDomain = "family-hub mcp-session v1\x00"
)

// maxSessionIDBytes caps a module's own session id. A longer one (a JWT fits well below it), or one with a byte
// outside visible ASCII, which MCP requires, is not handed to the caller (validSessionID), and a wrapped id longer than
// the cap allows is refused before its tag is computed.
const maxSessionIDBytes = 512

// sessionBinder ties the session ids a module hands out to the grant of the caller who got them. On the way out a
// module's id becomes "<tag>.<id>", the tag an HMAC of the module, the grant and the id; on the way in the tag must
// match the caller's own grant, and the module sees its own id again. Another person's session id, even with a
// valid token of the caller's own, is refused before it reaches a module that keys anything on it.
type sessionBinder struct{ key []byte }

func (s sessionBinder) tag(m core.ModuleID, g core.GrantID, id string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(sessionTagDomain))
	mac.Write([]byte(m))
	mac.Write([]byte{0})
	mac.Write([]byte(g))
	mac.Write([]byte{0})
	mac.Write([]byte(id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:sessionTagLen]
}

// wrap is the session id the caller of grant g sees for the module's id.
func (s sessionBinder) wrap(m core.ModuleID, g core.GrantID, id string) string {
	return s.tag(m, g, id) + "." + id
}

// unwrap returns the module's own session id of wrapped, if wrapped was handed to the caller of grant g.
func (s sessionBinder) unwrap(m core.ModuleID, g core.GrantID, wrapped string) (string, bool) {
	if len(wrapped) <= sessionTagLen+1 || len(wrapped) > sessionTagLen+1+maxSessionIDBytes ||
		wrapped[sessionTagLen] != '.' {
		return "", false
	}
	id := wrapped[sessionTagLen+1:]
	if !hmac.Equal([]byte(wrapped[:sessionTagLen]), []byte(s.tag(m, g, id))) {
		return "", false
	}
	return id, true
}

// validSessionID reports whether a module's session id may be handed to a caller: 1 to maxSessionIDBytes bytes of
// visible ASCII (0x21 to 0x7E), as MCP requires of it.
func validSessionID(id string) bool {
	if id == "" || len(id) > maxSessionIDBytes {
		return false
	}
	for i := range len(id) {
		if id[i] < 0x21 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

// newSessionKey returns 32 random bytes.
func newSessionKey() []byte {
	k := make([]byte, sessionKeyBytes)
	_, _ = rand.Read(k) // crypto/rand.Read never returns an error since Go 1.24
	return k
}

// LoadSessionKey reads SessionKeyFile from the keys directory dir or, when there is none, makes one and writes it.
func LoadSessionKey(dir string, log *zap.Logger) ([]byte, error) {
	if dir == "" {
		return nil, errors.New("gateway: the keys directory is not set")
	}
	if log == nil {
		log = zap.NewNop()
	}
	path := filepath.Join(dir, SessionKeyFile)
	b, err := os.ReadFile(path) //nolint:gosec // G304: the hub's own keys directory
	if errors.Is(err, fs.ErrNotExist) {
		key := newSessionKey()
		if err := writeSessionKey(dir, path, key); err != nil {
			return nil, err
		}
		log.Info("session key made", zap.String("file", SessionKeyFile))
		return key, nil
	}
	if err != nil {
		return nil, fmt.Errorf("gateway: %w", err)
	}
	key, err := parseSessionKey(b)
	if err != nil {
		return nil, fmt.Errorf("gateway: %s: %w", path, err)
	}
	if err := tightenSessionKey(path, log); err != nil {
		return nil, err
	}
	return key, nil
}

// parseSessionKey reads one PEM block of sessionKeyPEM holding exactly 32 bytes.
func parseSessionKey(b []byte) ([]byte, error) {
	block, rest := pem.Decode(b)
	if block == nil || block.Type != sessionKeyPEM || len(block.Headers) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("not a single %q PEM block", sessionKeyPEM)
	}
	if len(block.Bytes) != sessionKeyBytes {
		return nil, fmt.Errorf("%d bytes, want %d", len(block.Bytes), sessionKeyBytes)
	}
	return block.Bytes, nil
}

// writeSessionKey writes key to path with mode 0600, atomically: a temporary file in the same directory, then a
// rename.
func writeSessionKey(dir, path string, key []byte) error {
	if err := os.MkdirAll(dir, sessionDirMode); err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	f, err := os.CreateTemp(dir, "."+SessionKeyFile+".*")
	if err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	tmp := f.Name()
	err = f.Chmod(sessionKeyMode)
	if err == nil {
		_, err = f.Write(pem.EncodeToMemory(&pem.Block{Type: sessionKeyPEM, Bytes: key}))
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
		return fmt.Errorf("gateway: write %s: %w", SessionKeyFile, err)
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: the hub's own keys directory
		_ = d.Sync() // only durability is lost if this fails
		_ = d.Close()
	}
	return nil
}

// tightenSessionKey sets an opened-up key file back to 0600, with a warning.
func tightenSessionKey(path string, log *zap.Logger) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	if st.Mode().Perm() == sessionKeyMode {
		return nil
	}
	if err := os.Chmod(path, sessionKeyMode); err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	log.Warn("session key file was readable by others; mode set to 0600", zap.String("file", SessionKeyFile),
		zap.String("was", st.Mode().Perm().String()))
	return nil
}
