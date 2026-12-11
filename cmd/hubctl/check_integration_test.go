//go:build integration

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestCheckHello runs the real check, with Docker, on examples/hello.
func TestCheckHello(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var out, errOut bytes.Buffer
	code := run(ctx, []string{"module", "check", filepath.Join("..", "..", "examples", "hello")}, &out, &errOut)
	assert.Equal(t, exitOK, code, "stdout:\n%s\nstderr:\n%s", out.String(), errOut.String())
	assert.Contains(t, out.String(), "PASS icon.png\n", "examples/hello ships its icon")
	assert.Contains(t, out.String(), "PASS form: get note\n", "the form, opened by the tab's own Add")
	assert.Contains(t, out.String(), "38 passed, 0 failed")
}
