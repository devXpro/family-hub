package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"rsc.io/qr"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
)

func TestFirstLink(t *testing.T) {
	out := "The setup link works once, until 2026-12-13T12:00:00Z (15m0s):\n\n" +
		"  https://hub.example.com/setup#t=abc_DEF-123\n\nOpen it on the device. https://hub.example.com/other\n"
	assert.Equal(t, "https://hub.example.com/setup#t=abc_DEF-123", firstLink([]byte(out)))
	assert.Empty(t, firstLink([]byte("no link here, http://hub.example.com is not https")))
}

// TestWriteQR reads the drawing back into modules and compares them with the code: every half block is in its place,
// and the quiet zone is white.
func TestWriteQR(t *testing.T) {
	const text = "https://hub.example.com/setup#t=0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJ"
	var out bytes.Buffer
	require.NoError(t, writeQR(&out, text))
	code, err := qr.Encode(text, qr.M)
	require.NoError(t, err)

	side := code.Size + 2*quietZone
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	require.Len(t, lines, (side+1)/2)
	for i, line := range lines {
		require.True(t, strings.HasPrefix(line, "\x1b[30;47m") && strings.HasSuffix(line, "\x1b[0m"), "line %d", i)
		cells := []rune(strings.TrimSuffix(strings.TrimPrefix(line, "\x1b[30;47m"), "\x1b[0m"))
		require.Len(t, cells, side, "line %d", i)
		for j, c := range cells {
			x, y := j-quietZone, 2*i-quietZone
			top := c == '█' || c == '▀'
			bottom := c == '█' || c == '▄'
			assert.Equal(t, code.Black(x, y), top, "module (%d,%d)", x, y)
			assert.Equal(t, code.Black(x, y+1), bottom, "module (%d,%d)", x, y+1)
		}
	}
	// The top left finder pattern: a full row of seven modules over a row that is black only at its ends.
	assert.Equal(t, "  █▀▀▀▀▀█", string([]rune(strings.TrimPrefix(lines[1], "\x1b[30;47m"))[:9]))
}

func TestAdminQR(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "fh-qr-") // a socket path must stay short (macOS: 103 bytes)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	reg := adminsock.NewRegistry()
	require.NoError(t, reg.Add(
		adminsock.Command{Name: "link", Summary: "prints a link", Run: func(_ context.Context, inv adminsock.Invocation) error {
			_, err := fmt.Fprint(inv.Out, "The link:\n\n  https://hub.example.com/setup#t=abc\n\nUse it once.\n")
			return err
		}},
		adminsock.Command{Name: "plain", Summary: "prints no link", Run: func(_ context.Context, inv adminsock.Invocation) error {
			_, err := fmt.Fprint(inv.Out, "nothing to scan\n")
			return err
		}},
		adminsock.Command{Name: "fail", Summary: "fails", Run: func(context.Context, adminsock.Invocation) error {
			return fmt.Errorf("refused, https://hub.example.com/x")
		}},
	))
	srv, err := adminsock.New(adminsock.Options{Path: filepath.Join(dir, "admin.sock"), Registry: reg})
	require.NoError(t, err)
	require.NoError(t, srv.Start(t.Context()))
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })
	t.Setenv("FH_DATA_DIR", dir)

	var out, errOut bytes.Buffer
	assert.Equal(t, adminsock.ExitOK, run([]string{"admin", "--qr", "link"}, nil, &out, &errOut), errOut.String())
	assert.True(t, strings.HasPrefix(out.String(), "The link:\n\n  https://hub.example.com/setup#t=abc\n"))
	assert.Contains(t, out.String(), "The same link as a QR code")
	assert.Contains(t, out.String(), "\x1b[30;47m")

	out.Reset()
	assert.Equal(t, adminsock.ExitOK, run([]string{"admin", "link"}, nil, &out, &errOut))
	assert.NotContains(t, out.String(), "QR")

	out.Reset()
	assert.Equal(t, adminsock.ExitOK, run([]string{"admin", "--qr", "plain"}, nil, &out, &errOut))
	assert.Equal(t, "nothing to scan\n", out.String())

	out.Reset()
	assert.Equal(t, adminsock.ExitFailed, run([]string{"admin", "--qr", "fail"}, nil, &out, &errOut))
	assert.NotContains(t, out.String(), "QR")

	// --qr alone is no command: an older hub answers --qr <command> the same way, and get.sh then runs it without.
	assert.Equal(t, adminsock.ExitUsage, run([]string{"admin", "--qr"}, nil, &out, &errOut))
}
