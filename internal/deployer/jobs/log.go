package jobs

import (
	"bytes"
	"slices"
	"sort"
	"strings"
	"sync"
)

const (
	// tailBytes is how much of a job's log is kept.
	tailBytes = 64 << 10
	// maxLine flushes a line that never ends, so the redaction still sees it whole up to this size.
	maxLine = 16 << 10
	// minSecret is the shortest value worth redacting; shorter ones would hide ordinary text.
	minSecret = 4
	redacted  = "[redacted]"
)

// logBuffer keeps the redacted tail of a job's log. It redacts whole lines, so a secret split across two writes
// is still found; a multi-line secret is redacted line by line.
type logBuffer struct {
	mu       sync.Mutex
	secrets  []string
	replacer *strings.Replacer
	partial  []byte
	tail     []byte
}

func newLog() *logBuffer { return &logBuffer{replacer: strings.NewReplacer()} }

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		l.commit(l.partial[:i+1])
		l.partial = append(l.partial[:0], l.partial[i+1:]...)
	}
	if len(l.partial) > maxLine {
		l.commit(append(l.partial, '\n'))
		l.partial = l.partial[:0]
	}
	return len(p), nil
}

func (l *logBuffer) commit(line []byte) {
	l.tail = append(l.tail, l.replacer.Replace(string(line))...)
	if len(l.tail) > 2*tailBytes {
		l.tail = cutTail(l.tail)
	}
}

// cutTail keeps the last tailBytes of b, starting at a line.
func cutTail(b []byte) []byte {
	if len(b) <= tailBytes {
		return b
	}
	cut := b[len(b)-tailBytes:]
	if i := bytes.IndexByte(cut, '\n'); i >= 0 && i+1 < len(cut) {
		cut = cut[i+1:]
	}
	return append([]byte(nil), cut...)
}

// Redact adds values to hide, and hides them in what is already kept.
func (l *logBuffer) Redact(values ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	added := false
	for _, v := range values {
		for _, part := range strings.Split(v, "\n") {
			part = strings.TrimSpace(part)
			if len(part) < minSecret || slices.Contains(l.secrets, part) {
				continue
			}
			l.secrets = append(l.secrets, part)
			added = true
		}
	}
	if !added {
		return
	}
	// Longer values first, so a secret that contains another is hidden whole.
	sort.Slice(l.secrets, func(i, j int) bool { return len(l.secrets[i]) > len(l.secrets[j]) })
	pairs := make([]string, 0, 2*len(l.secrets))
	for _, s := range l.secrets {
		pairs = append(pairs, s, redacted)
	}
	l.replacer = strings.NewReplacer(pairs...)
	l.tail = []byte(l.replacer.Replace(string(l.tail)))
}

// redactString hides the secrets in s, e.g. in a step's detail.
func (l *logBuffer) redactString(s string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.replacer.Replace(s)
}

// Tail returns the kept log: whole lines only, since an unfinished line may hold the first part of a secret
// whose rest has not been written yet.
func (l *logBuffer) Tail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(cutTail(l.tail))
}

// flush ends the unfinished last line when the job is over.
func (l *logBuffer) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.partial) > 0 {
		l.commit(append(l.partial, '\n'))
		l.partial = l.partial[:0]
	}
}
