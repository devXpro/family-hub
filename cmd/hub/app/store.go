package app

import (
	"context"
	"strconv"
	"sync"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
)

// stampedStore is the core.Store every package gets, the gatekeeper's included: each audit entry carries its actor's
// name as it was when the entry was written (actorname), whichever package writes it, also inside a transaction
// (which travels in the context). Failed anonymous sign-ins are capped on the way (loginFails).
type stampedStore struct {
	core.Store
	fails *loginFails
}

// stampAudit decorates the store, and writes the sign-in failures it held back once a minute and at stop.
func stampAudit(lc fx.Lifecycle, s core.Store, log *zap.Logger) core.Store {
	st := stampedStore{Store: s, fails: newLoginFails(time.Now)}
	loop, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				t := time.NewTicker(loginFailFlush)
				defer t.Stop()
				for {
					select {
					case <-loop.Done():
						return
					case <-t.C:
						st.fails.flush(loop, s.Audit(), log)
					}
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			cancel()
			<-done
			st.fails.flush(ctx, s.Audit(), log)
			return nil
		},
	})
	return st
}

func (s stampedStore) Audit() core.AuditStore {
	return stampedAudit{AuditStore: s.Store.Audit(), people: s.People(), fails: s.fails}
}

type stampedAudit struct {
	core.AuditStore
	people core.PersonStore
	fails  *loginFails
}

func (a stampedAudit) Append(ctx context.Context, e core.AuditEntry) error {
	if !a.fails.admit(e) {
		return nil
	}
	return a.AuditStore.Append(ctx, actorname.Stamp(ctx, a.people, e))
}

// Failed anonymous sign-ins are system audit entries that anybody on the internet can cause. The gatekeeper
// writes at most one auth.login.fail entry per address group (an IPv4 address or an IPv6 /64) a minute, but for up
// to 4096 groups a minute. The hub lets loginFailBurst of those entries through at once and loginFailRate an hour
// after that. The failures of the entries it holds back are added up and written as one entry without an address
// once a minute. A hub that is not under attack never gets there.
const (
	actionLoginFail = "auth.login.fail"
	loginFailBurst  = 30
	loginFailRate   = 60 // entries an hour
	loginFailFlush  = time.Minute
)

// loginFails is a token bucket for the anonymous auth.login.fail entries, and the failures held back.
type loginFails struct {
	now func() time.Time

	mu     sync.Mutex
	tokens float64
	last   time.Time
	held   int
}

func newLoginFails(now func() time.Time) *loginFails {
	return &loginFails{now: now, tokens: loginFailBurst, last: now()}
}

// admit reports whether e is written now. An anonymous auth.login.fail entry takes a token; without one, its count
// is held for the next flush. Every other entry passes.
func (f *loginFails) admit(e core.AuditEntry) bool {
	if f == nil || e.Action != actionLoginFail || e.AccountID != "" {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if d := now.Sub(f.last); d > 0 {
		f.tokens = min(loginFailBurst, f.tokens+loginFailRate*d.Hours())
		f.last = now
	}
	if f.tokens >= 1 {
		f.tokens--
		return true
	}
	n, err := strconv.Atoi(e.Detail["count"])
	if err != nil || n < 1 {
		n = 1
	}
	f.held += n
	return false
}

// flush writes the failures held back as one auth.login.fail entry without an address; a failed write keeps them
// for the next flush.
func (f *loginFails) flush(ctx context.Context, audit core.AuditStore, log *zap.Logger) {
	f.mu.Lock()
	n := f.held
	f.held = 0
	f.mu.Unlock()
	if n == 0 {
		return
	}
	e := core.AuditEntry{At: f.now().UTC(), Action: actionLoginFail, Detail: map[string]string{"count": strconv.Itoa(n)}}
	if err := audit.Append(ctx, e); err != nil {
		log.Warn("app: cannot audit the held sign-in failures", zap.Error(err))
		f.mu.Lock()
		f.held += n
		f.mu.Unlock()
	}
}
