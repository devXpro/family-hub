// Package secretfile reads a secret the push relay is given as a file: the APNs key, the FCM service account. The
// checks are the same for both, so that neither is read from a file another user could read or swap.
package secretfile

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// Read reads the file at path, at most limit+1 bytes: the caller refuses more than limit with its own words. The file
// must be a regular file of the process's own user that nobody else may read or write, and that is not executable
// (0400 or 0600). What an error says is about the file, never what is in it.
func Read(path string, limit int64) ([]byte, error) {
	// O_NONBLOCK: a FIFO in its place fails the check below instead of hanging the open.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the operator names the key file
	if err != nil {
		return nil, fmt.Errorf("the key file: %w", err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("the key file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("the key file %s is not a regular file", path)
	}
	if perm := fi.Mode().Perm(); perm&0o177 != 0 {
		return nil, fmt.Errorf("the key file %s has mode %04o and it is a secret: chmod 400 %s", path, perm, path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int64(st.Uid) != int64(os.Geteuid()) {
		return nil, fmt.Errorf("the key file %s belongs to uid %d, not to this process's user (uid %d)", path,
			st.Uid, os.Geteuid())
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("the key file: %w", err)
	}
	return raw, nil
}
