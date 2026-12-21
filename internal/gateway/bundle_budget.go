package gateway

import (
	"errors"
	"io"
	"sync"

	"github.com/devXpro/family-hub/internal/core"
)

// The bundle reads a module's whole answer to a tool call before the MCP SDK writes it to the assistant again, so,
// unlike the module door, which streams an answer through, it holds every answer in memory until the assistant has
// read it, several times its size at the peak. The answer budget bounds what all bundle answers in flight hold: the
// bytes read from modules count against it as they arrive, hub-wide and per account (so one family cannot take all
// of it), until the bundle request has written its answer. A call whose answer finds no room is a tool error ("busy,
// try again"), and its bytes go back at once. With the per-answer cap (maxModuleAnswerBytes) and the write deadline
// (bundleWriteTimeout) an assistant that does not read holds its share for a minute at most.

const (
	// defaultAnswerBudget is what all bundle answers in flight may hold, up to about eight times as much on the heap
	// at the peak, mostly the SDK's garbage (docs/SECURITY.md, "Bundle door"; bundle_memory_test.go): it keeps the hub
	// under its GOMEMLIMIT and its container's memory limit (deploy/compose.yml).
	defaultAnswerBudget = 16 << 20
	// defaultAccountAnswerBudget is one account's share of it: two answers of the largest size at once, or three
	// attachments of 2 MB.
	defaultAccountAnswerBudget = 8 << 20
)

// errBundleBusy is an answer that found no room in the budget.
var errBundleBusy = errors.New("the bundle's answer budget is used up")

// answerBudget counts the bytes of bundle answers in flight. It is safe for concurrent use.
type answerBudget struct {
	total, perAccount int64

	mu        sync.Mutex
	used      int64
	byAccount map[core.AccountID]int64
}

func newAnswerBudget(total, perAccount int64) *answerBudget {
	return &answerBudget{total: total, perAccount: perAccount, byAccount: map[core.AccountID]int64{}}
}

// take counts n more bytes for account a, reporting false, and counting nothing, when the hub or a has no room.
func (b *answerBudget) take(a core.AccountID, n int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used+n > b.total || b.byAccount[a]+n > b.perAccount {
		return false
	}
	b.used += n
	b.byAccount[a] += n
	return true
}

// give returns n bytes of account a.
func (b *answerBudget) give(a core.AccountID, n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= n
	if b.byAccount[a] -= n; b.byAccount[a] <= 0 {
		delete(b.byAccount, a)
	}
}

// inUse is what the budget holds now, hub-wide and for account a.
func (b *answerBudget) inUse(a core.AccountID) (total, account int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, b.byAccount[a]
}

// answerLease is what one bundle request holds of the budget; release gives it all back.
type answerLease struct {
	budget  *answerBudget
	account core.AccountID

	mu   sync.Mutex
	held int64
}

func (b *answerBudget) lease(a core.AccountID) *answerLease {
	return &answerLease{budget: b, account: a}
}

func (l *answerLease) take(n int) bool {
	if !l.budget.take(l.account, int64(n)) {
		return false
	}
	l.mu.Lock()
	l.held += int64(n)
	l.mu.Unlock()
	return true
}

// release gives back everything the lease holds. It may be called more than once.
func (l *answerLease) release() {
	l.mu.Lock()
	n := l.held
	l.held = 0
	l.mu.Unlock()
	if n > 0 {
		l.budget.give(l.account, n)
	}
}

// leaseReader counts what it reads against its lease, and fails with errBundleBusy when the lease finds no room.
type leaseReader struct {
	r     io.Reader
	lease *answerLease
}

func (r leaseReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 && !r.lease.take(n) {
		return 0, errBundleBusy
	}
	return n, err
}
