package jobs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogRedactsAcrossWrites(t *testing.T) {
	l := newLog()
	l.Redact("secret-value")
	_, _ = l.Write([]byte("abc secr"))
	_, _ = l.Write([]byte("et-value def\n"))
	assert.Equal(t, "abc [redacted] def\n", l.Tail())
}

func TestLogRedactsWhatWasWrittenBefore(t *testing.T) {
	l := newLog()
	_, _ = l.Write([]byte("token tok-12345 in a line\n"))
	l.Redact("tok-12345")
	assert.Equal(t, "token [redacted] in a line\n", l.Tail())
	assert.Equal(t, "detail [redacted]", l.redactString("detail tok-12345"))
}

func TestLogRedactsMultiLineSecretsAndSkipsShortOnes(t *testing.T) {
	l := newLog()
	l.Redact("-----BEGIN KEY-----\nAAAABBBBCCCC\n-----END KEY-----", "abc", "")
	_, _ = l.Write([]byte("-----BEGIN KEY-----\nAAAABBBBCCCC\n-----END KEY-----\nabc\n"))
	assert.Equal(t, "[redacted]\n[redacted]\n[redacted]\nabc\n", l.Tail())
}

func TestLogLongerSecretsFirst(t *testing.T) {
	l := newLog()
	l.Redact("pass", "password123")
	_, _ = l.Write([]byte("password123 pass\n"))
	assert.Equal(t, "[redacted] [redacted]\n", l.Tail())
}

func TestLogHoldsBackTheUnfinishedLine(t *testing.T) {
	l := newLog()
	l.Redact("secret-value")
	_, _ = l.Write([]byte("done\nsecr"))
	assert.Equal(t, "done\n", l.Tail(), "half a secret is never shown")
	l.flush()
	assert.Equal(t, "done\nsecr\n", l.Tail())
}

func TestLogKeepsTheTail(t *testing.T) {
	l := newLog()
	for i := range 20000 {
		_, _ = fmt.Fprintf(l, "line %05d of the build output\n", i)
	}
	tail := l.Tail()
	assert.LessOrEqual(t, len(tail), tailBytes)
	assert.True(t, strings.HasPrefix(tail, "line "), "the tail starts at a line")
	assert.True(t, strings.HasSuffix(tail, "line 19999 of the build output\n"))
}

func TestLogFlushesEndlessLines(t *testing.T) {
	l := newLog()
	_, _ = l.Write([]byte(strings.Repeat("x", maxLine+10)))
	assert.Len(t, l.Tail(), maxLine+11)
}
