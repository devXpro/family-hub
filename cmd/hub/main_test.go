package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
)

func TestRun(t *testing.T) {
	var out, errOut bytes.Buffer
	assert.Equal(t, adminsock.ExitUsage, run(nil, nil, &out, &errOut))
	assert.Contains(t, errOut.String(), "usage:")
	assert.Equal(t, adminsock.ExitUsage, run([]string{"bogus"}, nil, &out, &errOut))
	assert.Equal(t, adminsock.ExitUsage, run([]string{"serve", "now"}, nil, &out, &errOut))
	assert.Equal(t, adminsock.ExitOK, run([]string{"help"}, nil, &out, &errOut))
}

func TestServeRefusesBadConfig(t *testing.T) {
	t.Setenv("FH_PUBLIC_URL", "http://hub.example.com")
	t.Setenv("FH_MONGO_URI_FILE", "/x")
	var errOut bytes.Buffer
	assert.Equal(t, 1, run([]string{"serve"}, nil, &bytes.Buffer{}, &errOut))
	assert.Contains(t, errOut.String(), "FH_PUBLIC_URL")
}

func TestAdminWithoutHub(t *testing.T) {
	t.Setenv("FH_DATA_DIR", t.TempDir())
	var errOut bytes.Buffer
	assert.Equal(t, adminsock.ExitFailed, run([]string{"admin", "status"}, nil, &bytes.Buffer{}, &errOut))
	assert.Contains(t, errOut.String(), "cannot reach the hub")
}

func TestLogger(t *testing.T) {
	l, err := newLogger(zapcore.WarnLevel)
	assert.NoError(t, err)
	assert.False(t, l.Core().Enabled(zapcore.InfoLevel))
}
