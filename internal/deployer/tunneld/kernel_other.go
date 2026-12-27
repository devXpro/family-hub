//go:build !linux

package tunneld

import "errors"

// NewKernel fails outside Linux: the daemon runs only in a Linux host's network namespace.
func NewKernel() (Kernel, error) {
	return nil, errors.New("the tunnel daemon runs on Linux only")
}
