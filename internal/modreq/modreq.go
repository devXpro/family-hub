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
//     second. Every request of an answer takes from that bucket, a repeat, a malformed one and a refusal too; past it
//     a request is answered 429 rate_limited, and the module is polled again only once its bucket has refilled, so a
//     module that floods costs the hub a bounded amount of work. Args longer than contract.RequestMaxArgs, or that
//     are no JSON object, are 400 invalid; an op nobody registered is 400 unknown_op. A handler that panics is 500
//     internal.
//   - A result is posted again contract.RequestResultRetries times with backoff, then dropped: the module's own
//     timeout then fails the call. At most maxPosting posts of a module run at once (past it a result waits for the
//     module to hand its request out again), and a stored result goes out again at most once per
//     Options.RepostEvery.
//   - A module's state remembers at most maxRemembered ids.
//   - Logs hold the module, the op, the request id and the status, never args or results; a module's lines per
//     request are rate limited, the rest counted.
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
	RepostEvery    time.Duration    // a stored result goes out again at most this often; 0 means contract.RequestResendSeconds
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
	o.RepostEvery = cmp.Or(o.RepostEvery, contract.RequestResendSeconds*time.Second)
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

// The bounds of the hub's work for one module, besides the contract's own (a module that floods: SR1 H3).
const (
	// maxRemembered caps the ids a module's state remembers: what its rate lets in over the time an id is remembered.
	maxRemembered = contract.RequestsPerSecond * contract.RequestRememberSeconds
	// maxPosting caps a module's result posts in flight.
	maxPosting = contract.RequestsMaxInFlight
	// logBurst and logEvery bound a module's log lines per request: logBurst at once, then one every logEvery; the
	// lines past that are counted, and the count is logged with the next line let through.
	logBurst = 20
	logEvery = 500 * time.Millisecond
)

// moduleState is what the service keeps of one module: its poll, its rate, its requests in flight and the ids it
// remembers. It outlives the module's poll, so a module started again keeps its ids and its rate.
type moduleState struct {
	stop     context.CancelFunc // ends the poll; nil while there is none
	limiter  *rate.Limiter
	inFlight int
	posting  int // result posts in flight
	seen     map[string]*entry
	lines    *rate.Limiter // the module's log lines per request
	muted    int           // lines not logged since the last one that was
}

// entry is a remembered request id: the result once it ran.
type entry struct {
	at     time.Time
	op     string
	done   bool
	result contract.RequestResult
	posted time.Time // when its result last went out; zero: not yet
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
			seen: map[string]*entry{}, lines: rate.NewLimiter(rate.Every(logEvery), logBurst)}
		s.mods[m] = st
	}
	return st
}

// line reports whether a log line of module m about one request may be written at now, and how many were not since
// the last one that was; s.mu is held.
func (st *moduleState) line(now time.Time) (bool, int) {
	if !st.lines.AllowN(now, 1) {
		st.muted++
		return false, 0
	}
	muted := st.muted
	st.muted = 0
	return true, muted
}

// logged writes a log line of module m about one request through the module's rate (moduleState.line).
func (s *Service) logged(m core.ModuleID, write func(muted int)) {
	s.mu.Lock()
	ok, muted := s.state(m).line(s.opts.Now())
	s.mu.Unlock()
	if ok {
		write(muted)
	}
}

// mutedField names the lines of the module that were not logged before this one, when there were any.
func mutedField(muted int) []zap.Field {
	if muted == 0 {
		return nil
	}
	return []zap.Field{zap.Int("lines_not_logged", muted)}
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
		if st.stop == nil && st.inFlight == 0 && st.posting == 0 && len(st.seen) == 0 {
			delete(s.mods, id)
		}
	}
}

// poll asks module m for its requests, one poll at a time, until ctx ends, and takes what each answer holds. While
// the module has contract.RequestsMaxInFlight requests running it is not asked. A poll that fails is tried again after
// a delay that doubles from RetryFirst up to RetryMax, and so is one whose module's manifest cannot be read: then
// nothing of the answer is taken, and the module keeps its queue.
func (s *Service) poll(ctx context.Context, m core.ModuleID) {
	log := s.log.With(zap.String("module", string(m)))
	var delay time.Duration
	fails, unknown := 0, 0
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
		ref, err := s.ref(ctx, m)
		if err != nil {
			unknown++
			delay = min(s.opts.RetryFirst<<min(unknown-1, 10), s.opts.RetryMax)
			s.logged(m, func(muted int) {
				log.Warn("modreq: cannot read the module's manifest; its requests wait in its queue",
					append([]zap.Field{zap.Error(err)}, mutedField(muted)...)...)
			})
			continue
		}
		unknown = 0
		over := false
		for _, r := range reqs {
			if s.take(m, ref, r) {
				over = true
			}
		}
		if over {
			// Past the bucket: the module keeps its queue, and is asked again once the bucket has refilled.
			delay = max(s.opts.MinGap, s.refill(m))
		}
	}
}

// refill is how long until module m's bucket is full again.
func (s *Service) refill(m core.ModuleID) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	lim := s.state(m).limiter
	missing := float64(lim.Burst()) - lim.TokensAt(s.opts.Now())
	if missing <= 0 {
		return 0
	}
	return time.Duration(missing / float64(lim.Limit()) * float64(time.Second))
}

// ref is module m as its requests see it, or the registry's error.
func (s *Service) ref(ctx context.Context, m core.ModuleID) (Ref, error) {
	_, man, err := s.deps.Registry.Get(ctx, m)
	if err != nil {
		return Ref{}, err
	}
	return Ref{ID: m, Manifest: man}, nil
}

// busy reports whether module m has contract.RequestsMaxInFlight requests running.
func (s *Service) busy(m core.ModuleID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state(m).inFlight >= contract.RequestsMaxInFlight
}

// take takes one request of module m and reports whether it was past the module's bucket or room (the poll then slows
// down). Every request takes a token of the bucket first, whatever it is. A malformed id is dropped. A remembered id
// gets its stored result again, at most once per Options.RepostEvery and only within the bucket, or nothing while it
// runs; with another op than the one it was remembered with it is dropped, unanswered. A new request past the bucket, the room in flight or the memory of ids is answered rate_limited and not
// remembered (it ran nothing); any other is remembered and runs in a goroutine of its own.
func (s *Service) take(m core.ModuleID, ref Ref, r contract.Request) (over bool) {
	now := s.opts.Now()
	s.mu.Lock()
	st := s.state(m)
	allowed := st.limiter.AllowN(now, 1)
	if !contract.RequestIDPattern.MatchString(r.ID) {
		s.mu.Unlock()
		s.logged(m, func(muted int) {
			s.log.Warn("modreq: dropped a request whose id is not of the contract's form: it cannot get a result",
				append([]zap.Field{zap.String("module", string(m)), zap.Int("id_bytes", len(r.ID))},
					mutedField(muted)...)...)
		})
		return !allowed
	}
	if e := st.seen[r.ID]; e != nil && e.op != r.Op {
		s.mu.Unlock()
		// The module reused an id for another op: this one runs nothing and gets nothing, since anything posted under
		// the id would answer the first op's call; the id keeps the first op's result, and the module's own timeout
		// ends the other call.
		s.logged(m, func(muted int) {
			s.log.Warn("modreq: a request came with the id of a request of another op; it is dropped",
				append([]zap.Field{zap.String("module", string(m)), zap.String("request", r.ID)}, mutedField(muted)...)...)
		})
		return !allowed
	}
	if e := st.seen[r.ID]; e != nil {
		repost := e.done && allowed && !now.Before(e.posted.Add(s.opts.RepostEvery))
		if repost {
			e.posted = now
		}
		res := e.result
		s.mu.Unlock()
		if repost {
			s.log.Debug("modreq: a request came again; it gets its result again", zap.String("module", string(m)),
				zap.String("request", r.ID))
			s.post(m, r.ID, res)
		}
		return !allowed
	}
	var refused *contract.RequestResult
	switch {
	case !allowed || st.inFlight >= contract.RequestsMaxInFlight || len(st.seen) >= maxRemembered:
		refused = &contract.RequestResult{Status: 429, Error: contract.RequestRateLimited}
		over = true
	default:
		st.inFlight++
		st.seen[r.ID] = &entry{at: now, op: r.Op}
	}
	s.mu.Unlock()
	if refused != nil {
		s.finish(m, r, *refused)
		return over
	}
	s.wg.Go(func() {
		defer func() {
			s.mu.Lock()
			s.state(m).inFlight--
			s.mu.Unlock()
		}()
		s.finish(m, r, s.run(ref, r))
	})
	return false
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

// finish remembers the result of request r of module m (when the id is remembered), logs it and posts it.
func (s *Service) finish(m core.ModuleID, r contract.Request, res contract.RequestResult) {
	s.mu.Lock()
	if e := s.state(m).seen[r.ID]; e != nil {
		e.done, e.result, e.posted = true, res, s.opts.Now()
	}
	s.mu.Unlock()
	op := r.Op
	if !opName.MatchString(op) {
		op = "(not an op name)"
	}
	s.logged(m, func(muted int) {
		s.log.Info("modreq: a module request", append([]zap.Field{zap.String("module", string(m)),
			zap.String("op", op), zap.String("request", r.ID), zap.Int("status", res.Status),
			zap.String("error", res.Error)}, mutedField(muted)...)...)
	})
	s.post(m, r.ID, res)
}

// post posts result res of request id to module m in the background: again after a failure, with a backoff that
// doubles from ResultBackoff, contract.RequestResultRetries times; then it is dropped. While maxPosting posts of the
// module are in flight it posts nothing: a remembered result goes out when the module hands its request out again.
func (s *Service) post(m core.ModuleID, id string, res contract.RequestResult) {
	s.mu.Lock()
	st := s.state(m)
	full := st.posting >= maxPosting
	if !full {
		st.posting++
	}
	s.mu.Unlock()
	if full {
		s.logged(m, func(muted int) {
			s.log.Warn("modreq: the module's result posts are full; a result waits for its request again",
				append([]zap.Field{zap.String("module", string(m)), zap.String("request", id)},
					mutedField(muted)...)...)
		})
		return
	}
	s.wg.Go(func() {
		defer func() {
			s.mu.Lock()
			s.state(m).posting--
			s.mu.Unlock()
		}()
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
		s.logged(m, func(muted int) {
			s.log.Warn("modreq: the module took no result; it is dropped", append([]zap.Field{
				zap.String("module", string(m)), zap.String("request", id), zap.Error(err)}, mutedField(muted)...)...)
		})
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
