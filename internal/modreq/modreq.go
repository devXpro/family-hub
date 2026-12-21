// Package modreq is the hub's side of the request channel (docs/CONTRACT.md, "Module requests"). For every running
// module whose manifest declares requests it keeps one long poll open to the module's GET /hub/v1/requests, runs each
// request the module hands out through the op registered under its name, and posts the result to the module's
// POST /hub/v1/requests/{id}/result. Every connection is the hub's: a module never calls the hub.
//
// Rules:
//   - The requesting module is the module the hub polled (Ref), never a value of the request.
//   - A request id is remembered for contract.RequestRememberSeconds: the same id again gets the stored result, or
//     nothing while the first one still runs, so an op runs once per id (within the hub's process). The memory ends
//     with the process: a handler gets the id (RequestID), and an op with an effect that lasts is idempotent by it.
//   - Per module at most contract.RequestsMaxInFlight requests run at once and contract.RequestsPerSecond are taken a
//     second; past either a request is answered 429 rate_limited. Args longer than contract.RequestMaxArgs, or that
//     are no JSON object, are 400 invalid; an op nobody registered is 400 unknown_op. A handler that panics is 500
//     internal.
//   - A result is posted again contract.RequestResultRetries times with backoff, then dropped: the module's own
//     timeout then fails the call.
//   - Logs hold the module, the op, the request id and the status, never args or results.
package modreq

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Ref is the module a request came from: the module the hub polled.
type Ref struct {
	ID       core.ModuleID
	Manifest contract.Manifest
}

// Handler runs one request of module m with its raw args, a JSON object of at most contract.RequestMaxArgs bytes (nil
// when the request has none), and returns what the op's definition says: the status, an error code (empty for a 2xx)
// and the result body, any value json.Marshal takes (nil for none). ctx carries the request's id (RequestID) and ends
// when the hub stops or after Options.HandlerTimeout.
type Handler func(ctx context.Context, m Ref, args json.RawMessage) (status int, code string, result any)

// Op is one operation modules may request, by its Name (e.g. contract.OpLiveCreate). Give ops to New, or provide them
// to the Fx group "modreq_ops" (a []Op tagged `group:"modreq_ops,flatten"` for several).
type Op struct {
	Name    string
	Handler Handler
}

// requestKey is the context key of the request id a handler runs for.
type requestKey struct{}

// RequestID is the id of the request a Handler runs for (contract.RequestIDPattern), "" outside one. The hub remembers
// ids in memory only, so a request the module hands out again after a restart of the hub runs again: an op with an
// effect that lasts makes itself idempotent by this id (live.create answers the session it made for the id).
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

// WithRequestID returns ctx carrying request id id, as the service gives it to a Handler (for tests and adapters).
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey{}, id)
}

// opName is the form of an op's name: dot-separated lowercase words, e.g. "live.create".
var opName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}(\.[a-z][a-z0-9_]{0,30}){1,3}$`)

// ModuleClient makes the hub's calls of the request channel to a module (internal/gateway's Caller).
type ModuleClient interface {
	// Requests is GET /hub/v1/requests?wait_s=<wait> with scope requests.
	Requests(ctx context.Context, m core.ModuleID, wait int) (contract.Requests, error)
	// RequestResult is POST /hub/v1/requests/{id}/result with scope requests.
	RequestResult(ctx context.Context, m core.ModuleID, id string, r contract.RequestResult) error
}

// Options tune the service. The zero value is the production setting.
type Options struct {
	SyncEvery      time.Duration    // how often the polls follow the registry; 0 means 5 s
	Wait           int              // the wait_s of a poll; 0 means contract.RequestsMaxWait
	RetryFirst     time.Duration    // after a failed poll, doubled each time; 0 means 1 s
	RetryMax       time.Duration    // the longest wait after failed polls; 0 means 30 s
	MinGap         time.Duration    // between two empty answers of a module that does not wait; 0 means 1 s
	HandlerTimeout time.Duration    // a request's time to run; 0 means 50 s, inside the module's own 60 s
	ResultBackoff  time.Duration    // the first wait before a result is posted again, doubled; 0 means 1 s
	SweepEvery     time.Duration    // how often old request ids are forgotten; 0 means 1 min
	Now            func() time.Time // nil: the system clock
}

func (o Options) withDefaults() Options {
	o.SyncEvery = cmp.Or(o.SyncEvery, 5*time.Second)
	o.Wait = cmp.Or(o.Wait, contract.RequestsMaxWait)
	o.RetryFirst = cmp.Or(o.RetryFirst, time.Second)
	o.RetryMax = cmp.Or(o.RetryMax, 30*time.Second)
	o.MinGap = cmp.Or(o.MinGap, time.Second)
	o.HandlerTimeout = cmp.Or(o.HandlerTimeout, 50*time.Second)
	o.ResultBackoff = cmp.Or(o.ResultBackoff, time.Second)
	o.SweepEvery = cmp.Or(o.SweepEvery, time.Minute)
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Deps are what the service needs.
type Deps struct {
	Registry core.ModuleRegistry
	Modules  ModuleClient
	Log      *zap.Logger // nil discards
}

// Service polls the modules and runs their requests; it is safe for concurrent use.
type Service struct {
	deps Deps
	opts Options
	log  *zap.Logger
	ops  map[string]Handler

	mu   sync.Mutex
	mods map[core.ModuleID]*moduleState

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// moduleState is what the service keeps of one module: its poll, its rate, its requests in flight and the ids it
// remembers. It outlives the module's poll, so a module started again keeps its ids and its rate.
type moduleState struct {
	stop     context.CancelFunc // ends the poll; nil while there is none
	limiter  *rate.Limiter
	inFlight int
	seen     map[string]*entry
}

// entry is a remembered request id: the result once it ran.
type entry struct {
	at     time.Time
	done   bool
	result contract.RequestResult
}

// New returns a Service with ops. Two ops of one name, or a name that is not of the "word.word" form, are an error.
func New(d Deps, o Options, ops ...Op) (*Service, error) {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Registry == nil || d.Modules == nil {
		return nil, fmt.Errorf("modreq: Deps.Registry and Deps.Modules are required")
	}
	s := &Service{deps: d, opts: o.withDefaults(), log: d.Log, ops: map[string]Handler{},
		mods: map[core.ModuleID]*moduleState{}}
	for _, op := range ops {
		if !opName.MatchString(op.Name) || op.Handler == nil {
			return nil, fmt.Errorf("modreq: op %q needs a name of the form word.word and a handler", op.Name)
		}
		if _, dup := s.ops[op.Name]; dup {
			return nil, fmt.Errorf("modreq: op %q is registered twice", op.Name)
		}
		s.ops[op.Name] = op.Handler
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s, nil
}

// Ops are the names of the registered ops.
func (s *Service) Ops() []string {
	out := make([]string, 0, len(s.ops))
	for name := range s.ops {
		out = append(out, name)
	}
	return out
}

// OnStart follows the registry: a poll for every running module that declares requests, now and every SyncEvery.
func (s *Service) OnStart(context.Context) error {
	s.every(s.opts.SyncEvery, s.sync)
	s.every(s.opts.SweepEvery, s.sweep)
	return nil
}

// OnStop ends the polls and waits for them, for the requests in flight and for the results being posted.
func (s *Service) OnStop(ctx context.Context) error {
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// every runs fn now and then every d until the service stops.
func (s *Service) every(d time.Duration, fn func(context.Context)) {
	s.wg.Go(func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			fn(s.ctx)
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// state is the state of module m; s.mu is held.
func (s *Service) state(m core.ModuleID) *moduleState {
	st := s.mods[m]
	if st == nil {
		st = &moduleState{limiter: rate.NewLimiter(contract.RequestsPerSecond, contract.RequestsPerSecond),
			seen: map[string]*entry{}}
		s.mods[m] = st
	}
	return st
}

// sync runs one poll per running module whose manifest declares requests, and stops the others.
func (s *Service) sync(ctx context.Context) {
	mods, err := s.deps.Registry.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("modreq: cannot list the modules", zap.Error(err))
		}
		return
	}
	want := map[core.ModuleID]bool{}
	for _, m := range mods {
		if m.State != core.ModuleRunning {
			continue
		}
		if man, err := modules.ManifestOf(m); err == nil && man.Requests {
			want[m.ID] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, st := range s.mods {
		if st.stop != nil && !want[id] {
			st.stop()
			st.stop = nil
		}
	}
	for id := range want {
		st := s.state(id)
		if st.stop != nil || ctx.Err() != nil {
			continue
		}
		pctx, stop := context.WithCancel(ctx)
		st.stop = stop
		s.wg.Go(func() { s.poll(pctx, id) })
	}
}

// sweep forgets the request ids older than contract.RequestRememberSeconds, and the state of modules that neither
// poll nor remember anything.
func (s *Service) sweep(context.Context) {
	cut := s.opts.Now().Add(-contract.RequestRememberSeconds * time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, st := range s.mods {
		for rid, e := range st.seen {
			if e.at.Before(cut) {
				delete(st.seen, rid)
			}
		}
		if st.stop == nil && st.inFlight == 0 && len(st.seen) == 0 {
			delete(s.mods, id)
		}
	}
}

// poll asks module m for its requests, one poll at a time, until ctx ends, and takes what each answer holds. While
// the module has contract.RequestsMaxInFlight requests running it is not asked. A poll that fails is tried again after
// a delay that doubles from RetryFirst up to RetryMax.
func (s *Service) poll(ctx context.Context, m core.ModuleID) {
	log := s.log.With(zap.String("module", string(m)))
	var delay time.Duration
	fails := 0
	for {
		if delay > 0 && !sleep(ctx, delay) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		delay = 0
		if s.busy(m) {
			delay = 100 * time.Millisecond
			continue
		}
		started := time.Now()
		batch, err := s.deps.Modules.Requests(ctx, m, s.opts.Wait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fails++
			delay = min(s.opts.RetryFirst<<min(fails-1, 10), s.opts.RetryMax)
			if fails == 1 {
				log.Warn("modreq: the module's requests do not answer; asking again later", zap.Error(err))
			}
			continue
		}
		if fails > 0 {
			log.Info("modreq: the module's requests answer again", zap.Int("failures", fails))
		}
		fails = 0
		reqs := batch.Requests
		if len(reqs) > contract.RequestsMaxBatch {
			log.Warn("modreq: the module handed out more requests than one answer holds; the rest come again",
				zap.Int("answered", len(reqs)), zap.Int("taken", contract.RequestsMaxBatch))
			reqs = reqs[:contract.RequestsMaxBatch]
		}
		if len(reqs) == 0 {
			if time.Since(started) < s.opts.MinGap {
				delay = s.opts.MinGap
			}
			continue
		}
		ref, ok := s.ref(ctx, m, log)
		for _, r := range reqs {
			s.take(m, ref, ok, r)
		}
	}
}

// ref is module m as its requests see it; ok is false when the registry cannot say.
func (s *Service) ref(ctx context.Context, m core.ModuleID, log *zap.Logger) (Ref, bool) {
	_, man, err := s.deps.Registry.Get(ctx, m)
	if err != nil {
		log.Warn("modreq: cannot read the module's manifest; its requests are answered unavailable", zap.Error(err))
		return Ref{ID: m}, false
	}
	return Ref{ID: m, Manifest: man}, true
}

// busy reports whether module m has contract.RequestsMaxInFlight requests running.
func (s *Service) busy(m core.ModuleID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state(m).inFlight >= contract.RequestsMaxInFlight
}

// take takes one request of module m: a remembered id gets its stored result again (or nothing while it runs), a
// request past the module's rate or room is answered rate_limited, and any other runs in a goroutine of its own.
// known is false when the module's manifest could not be read: the request is answered unavailable.
func (s *Service) take(m core.ModuleID, ref Ref, known bool, r contract.Request) {
	if !contract.RequestIDPattern.MatchString(r.ID) {
		s.log.Warn("modreq: dropped a request whose id is not of the contract's form: it cannot get a result",
			zap.String("module", string(m)), zap.Int("id_bytes", len(r.ID)))
		return
	}
	now := s.opts.Now()
	s.mu.Lock()
	st := s.state(m)
	if e := st.seen[r.ID]; e != nil {
		done, res := e.done, e.result
		s.mu.Unlock()
		if done {
			s.log.Debug("modreq: a request came again; it gets its result again", zap.String("module", string(m)),
				zap.String("request", r.ID))
			s.post(m, r.ID, res)
		}
		return
	}
	var refused *contract.RequestResult
	switch {
	case !known:
		refused = &contract.RequestResult{Status: 503, Error: contract.RequestUnavailable}
	case st.inFlight >= contract.RequestsMaxInFlight || !st.limiter.AllowN(now, 1):
		refused = &contract.RequestResult{Status: 429, Error: contract.RequestRateLimited}
	default:
		st.inFlight++
	}
	st.seen[r.ID] = &entry{at: now}
	s.mu.Unlock()
	if refused != nil {
		s.finish(m, r, *refused)
		return
	}
	s.wg.Go(func() {
		defer func() {
			s.mu.Lock()
			s.state(m).inFlight--
			s.mu.Unlock()
		}()
		s.finish(m, r, s.run(ref, r))
	})
}

// run runs request r of module ref through its op.
func (s *Service) run(ref Ref, r contract.Request) (res contract.RequestResult) {
	args := r.Args
	switch {
	case len(args) > contract.RequestMaxArgs:
		return contract.RequestResult{Status: 400, Error: contract.RequestInvalid}
	case len(args) == 0 || bytes.Equal(bytes.TrimSpace(args), []byte("null")):
		args = nil
	case !isObject(args):
		return contract.RequestResult{Status: 400, Error: contract.RequestInvalid}
	}
	h := s.ops[r.Op]
	if h == nil {
		return contract.RequestResult{Status: 400, Error: contract.RequestUnknownOp}
	}
	ctx, cancel := context.WithTimeout(WithRequestID(s.ctx, r.ID), s.opts.HandlerTimeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("modreq: an op panicked", zap.String("module", string(ref.ID)), zap.String("op", r.Op),
				zap.String("request", r.ID), zap.String("panic", fmt.Sprint(v)))
			res = contract.RequestResult{Status: 500, Error: contract.RequestInternal}
		}
	}()
	status, code, result := h(ctx, ref, args)
	if status < 200 || status > 599 {
		s.log.Error("modreq: an op answered no HTTP status", zap.String("op", r.Op), zap.Int("status", status))
		return contract.RequestResult{Status: 500, Error: contract.RequestInternal}
	}
	res = contract.RequestResult{Status: status, Error: code}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			s.log.Error("modreq: an op's result does not encode", zap.String("op", r.Op), zap.Error(err))
			return contract.RequestResult{Status: 500, Error: contract.RequestInternal}
		}
		res.Result = raw
	}
	return res
}

// isObject reports whether raw is one JSON object.
func isObject(raw json.RawMessage) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

// finish remembers the result of request r of module m, logs it and posts it.
func (s *Service) finish(m core.ModuleID, r contract.Request, res contract.RequestResult) {
	s.mu.Lock()
	if e := s.state(m).seen[r.ID]; e != nil {
		e.done, e.result = true, res
	}
	s.mu.Unlock()
	op := r.Op
	if !opName.MatchString(op) {
		op = "(not an op name)"
	}
	s.log.Info("modreq: a module request", zap.String("module", string(m)), zap.String("op", op),
		zap.String("request", r.ID), zap.Int("status", res.Status), zap.String("error", res.Error))
	s.post(m, r.ID, res)
}

// post posts result res of request id to module m in the background: again after a failure, with a backoff that
// doubles from ResultBackoff, contract.RequestResultRetries times; then it is dropped.
func (s *Service) post(m core.ModuleID, id string, res contract.RequestResult) {
	s.wg.Go(func() {
		wait := s.opts.ResultBackoff
		var err error
		for attempt := 0; attempt <= contract.RequestResultRetries; attempt++ {
			if attempt > 0 {
				if !sleep(s.ctx, wait) {
					return
				}
				wait *= 2
			}
			if err = s.deps.Modules.RequestResult(s.ctx, m, id, res); err == nil || s.ctx.Err() != nil {
				return
			}
		}
		s.log.Warn("modreq: the module took no result; it is dropped", zap.String("module", string(m)),
			zap.String("request", id), zap.Error(err))
	})
}

// sleep waits d, or until ctx ends: false then.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
