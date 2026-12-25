package modreq

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// fakeRegistry holds the modules by id.
type fakeRegistry struct {
	mu   sync.Mutex
	mods map[core.ModuleID]core.Module
	fail error
}

func (f *fakeRegistry) put(id core.ModuleID, state core.ModuleState, requests bool) {
	man := contract.Manifest{Contract: 1, ID: string(id), Requests: requests}
	raw, _ := json.Marshal(man)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mods[id] = core.Module{ID: id, State: state, Manifest: raw}
}

func (f *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return core.Module{}, contract.Manifest{}, f.fail
	}
	m, ok := f.mods[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	var man contract.Manifest
	_ = json.Unmarshal(m.Manifest, &man)
	return m, man, nil
}

func (f *fakeRegistry) List(context.Context) ([]core.Module, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]core.Module, 0, len(f.mods))
	for _, m := range f.mods {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeRegistry) Enabled(context.Context, core.AccountID, core.ModuleID) (bool, error) {
	return true, nil
}
func (f *fakeRegistry) Allowed(context.Context, core.Person, core.ModuleID) (bool, error) {
	return true, nil
}
func (f *fakeRegistry) May(context.Context, core.Person, core.ModuleID) (bool, error) {
	return true, nil
}

// posted is one result the hub posted.
type posted struct {
	module core.ModuleID
	id     string
	res    contract.RequestResult
}

// fakeClient is the modules' side of the channel: each poll takes the next queued batch, or answers an empty list
// after a short wait.
type fakeClient struct {
	mu       sync.Mutex
	batches  map[core.ModuleID][]contract.Requests
	pollErr  error
	polls    map[core.ModuleID]int
	waits    []int
	results  []posted
	failPost int // the next posts that fail
	posts    int // every post, failed ones too
}

func newFakeClient() *fakeClient {
	return &fakeClient{batches: map[core.ModuleID][]contract.Requests{}, polls: map[core.ModuleID]int{}}
}

// queue queues a batch of module photos, the module of the tests.
func (f *fakeClient) queue(reqs ...contract.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches["photos"] = append(f.batches["photos"], contract.Requests{Requests: reqs})
}

func (f *fakeClient) Requests(ctx context.Context, m core.ModuleID, wait int) (contract.Requests, error) {
	f.mu.Lock()
	f.polls[m]++
	f.waits = append(f.waits, wait)
	err := f.pollErr
	var b *contract.Requests
	if q := f.batches[m]; err == nil && len(q) > 0 {
		b, f.batches[m] = &q[0], q[1:]
	}
	f.mu.Unlock()
	if err != nil {
		return contract.Requests{}, err
	}
	if b != nil {
		return *b, nil
	}
	t := time.NewTimer(20 * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return contract.Requests{}, ctx.Err()
	case <-t.C:
		return contract.Requests{Requests: []contract.Request{}}, nil
	}
}

func (f *fakeClient) RequestResult(_ context.Context, m core.ModuleID, id string, r contract.RequestResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts++
	if f.failPost > 0 {
		f.failPost--
		return errors.New("the module is away")
	}
	f.results = append(f.results, posted{module: m, id: id, res: r})
	return nil
}

func (f *fakeClient) got() []posted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]posted(nil), f.results...)
}

func (f *fakeClient) pollsOf(m core.ModuleID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.polls[m]
}

// clock is a settable clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type env struct {
	reg    *fakeRegistry
	client *fakeClient
	svc    *Service
	clock  *clock
	logs   *observer.ObservedLogs
}

func start(t *testing.T, ops ...Op) *env {
	t.Helper()
	e := &env{reg: &fakeRegistry{mods: map[core.ModuleID]core.Module{}}, client: newFakeClient(),
		clock: &clock{now: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)}}
	e.reg.put("photos", core.ModuleRunning, true)
	obs, logs := observer.New(zapcore.DebugLevel)
	e.logs = logs
	svc, err := New(Deps{Registry: e.reg, Modules: e.client, Log: zap.New(obs)}, Options{SyncEvery: 20 * time.Millisecond,
		RetryFirst: 5 * time.Millisecond, RetryMax: 20 * time.Millisecond, MinGap: 5 * time.Millisecond,
		ResultBackoff: time.Millisecond, Now: e.clock.Now}, ops...)
	require.NoError(t, err)
	e.svc = svc
	require.NoError(t, svc.OnStart(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		assert.NoError(t, svc.OnStop(ctx))
	})
	return e
}

// results waits for n results and returns them by request id.
func (e *env) results(t *testing.T, n int) map[string]contract.RequestResult {
	t.Helper()
	require.Eventually(t, func() bool { return len(e.client.got()) >= n }, 5*time.Second, 5*time.Millisecond,
		"%d results expected", n)
	out := map[string]contract.RequestResult{}
	for _, p := range e.client.got() {
		out[p.id] = p.res
	}
	return out
}

func id(n int) string { return "r-" + strings.Repeat("0", 15-len(itoa(n))) + "a" + itoa(n) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// echo is an op that answers 201 with its args, the module it came from and the request's id.
func echo(calls *atomic.Int32) Op {
	return Op{Name: "test.echo", Handler: func(ctx context.Context, m Ref, args json.RawMessage) (int, string, any) {
		calls.Add(1)
		return 201, "", map[string]any{"module": m.ID, "requests": m.Manifest.Requests, "args": args,
			"id": RequestID(ctx)}
	}}
}

// TestRunsAndPosts: a request the module hands out runs through its op with the polled module as its module, and the
// result goes back with the op's status and body; the poll asks with the contract's wait.
func TestRunsAndPosts(t *testing.T) {
	var calls atomic.Int32
	e := start(t, echo(&calls))
	e.client.queue(contract.Request{ID: id(1), Op: "test.echo", Args: json.RawMessage(`{"marker":"Args-marker-1"}`)})
	got := e.results(t, 1)[id(1)]
	assert.Equal(t, 201, got.Status)
	assert.Empty(t, got.Error)
	assert.JSONEq(t, `{"module":"photos","requests":true,"args":{"marker":"Args-marker-1"},"id":"`+id(1)+`"}`,
		string(got.Result), "the handler knows the request's id")
	assert.Empty(t, RequestID(context.Background()))
	assert.Equal(t, "r-0123456789abcdef", RequestID(WithRequestID(context.Background(), "r-0123456789abcdef")))
	assert.Equal(t, int32(1), calls.Load())
	e.client.mu.Lock()
	assert.Equal(t, contract.RequestsMaxWait, e.client.waits[0])
	e.client.mu.Unlock()
	for _, l := range e.logs.All() {
		assert.NotContains(t, l.Message+" "+fieldsOf(l), "Args-marker", "no args in a log")
	}
	assert.NotEmpty(t, e.logs.FilterMessage("modreq: a module request").FilterField(zap.String("request", id(1))).All())
}

func fieldsOf(l observer.LoggedEntry) string {
	b, _ := json.Marshal(l.ContextMap())
	return string(b)
}

// TestRefusals: an unknown op, args that are no object or too long, a panic and a status out of range.
func TestRefusals(t *testing.T) {
	e := start(t, Op{Name: "test.panic", Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) {
		panic("boom")
	}}, Op{Name: "test.zero", Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) {
		return 0, "", nil
	}}, Op{Name: "test.args", Handler: func(_ context.Context, _ Ref, args json.RawMessage) (int, string, any) {
		return 200, "", map[string]bool{"none": args == nil}
	}}, Op{Name: "test.result", Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) {
		return 200, "", func() {} // does not encode
	}})
	e.client.queue(
		contract.Request{ID: id(1), Op: "nope.op"},
		contract.Request{ID: id(2), Op: "test.args", Args: json.RawMessage(`[1,2]`)},
		contract.Request{ID: id(3), Op: "test.args", Args: json.RawMessage(`"` + strings.Repeat("a", contract.RequestMaxArgs) + `"`)},
		contract.Request{ID: id(4), Op: "test.args", Args: json.RawMessage(`null`)},
		contract.Request{ID: id(5), Op: "test.args"},
		contract.Request{ID: id(6), Op: "test.panic"},
		contract.Request{ID: id(7), Op: "test.zero"},
		contract.Request{ID: id(8), Op: "test.result"},
		contract.Request{ID: "../../status", Op: "test.args"},
	)
	got := e.results(t, 8)
	assert.Equal(t, contract.RequestResult{Status: 400, Error: contract.RequestUnknownOp}, got[id(1)])
	assert.Equal(t, contract.RequestResult{Status: 400, Error: contract.RequestInvalid}, got[id(2)])
	assert.Equal(t, contract.RequestResult{Status: 400, Error: contract.RequestInvalid}, got[id(3)])
	assert.JSONEq(t, `{"none":true}`, string(got[id(4)].Result), "null args are none")
	assert.JSONEq(t, `{"none":true}`, string(got[id(5)].Result))
	assert.Equal(t, contract.RequestResult{Status: 500, Error: contract.RequestInternal}, got[id(6)])
	assert.Equal(t, contract.RequestResult{Status: 500, Error: contract.RequestInternal}, got[id(7)])
	assert.Equal(t, contract.RequestResult{Status: 500, Error: contract.RequestInternal}, got[id(8)])
	time.Sleep(50 * time.Millisecond)
	assert.Len(t, e.client.got(), 8, "a request without a valid id gets no result")
	assert.NotEmpty(t, e.logs.FilterMessageSnippet("dropped a request whose id").All())
	assert.NotEmpty(t, e.logs.FilterMessage("modreq: an op panicked").All())
}

// TestSameIDOnce: a request handed out again runs once; while it runs the repeat gets nothing, once it is done the
// repeat gets the stored result again, at most once per RepostEvery; the id with another op is dropped, unanswered.
func TestSameIDOnce(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	e := start(t, Op{Name: "test.slow", Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) {
		calls.Add(1)
		<-release
		return 204, "", nil
	}})
	r := contract.Request{ID: id(1), Op: "test.slow"}
	e.client.queue(r)
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 5*time.Second, 5*time.Millisecond)
	before := e.client.pollsOf("photos")
	e.client.queue(r)
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= before+2 }, 5*time.Second,
		5*time.Millisecond)
	assert.Empty(t, e.client.got(), "a repeat while it runs gets nothing")
	close(release)
	got := e.results(t, 1)
	assert.Equal(t, 204, got[id(1)].Status)
	repeat := func() {
		before := e.client.pollsOf("photos")
		e.client.queue(r)
		require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= before+2 }, 5*time.Second,
			5*time.Millisecond)
	}
	repeat()
	assert.Len(t, e.client.got(), 1, "within RepostEvery of its post the result does not go out again")
	e.clock.add(contract.RequestResendSeconds * time.Second)
	repeat()
	require.Eventually(t, func() bool { return len(e.client.got()) == 2 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, e.client.got()[0], e.client.got()[1], "the stored result again")
	repeat()
	assert.Len(t, e.client.got(), 2, "once per RepostEvery")
	assert.Equal(t, int32(1), calls.Load(), "never run twice")

	// The same id with another op: dropped, with nothing posted under the id, which keeps its first op's result.
	e.clock.add(contract.RequestResendSeconds * time.Second)
	before = e.client.pollsOf("photos")
	e.client.queue(contract.Request{ID: id(1), Op: "test.other"})
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= before+2 }, 5*time.Second,
		5*time.Millisecond)
	assert.Len(t, e.client.got(), 2, "nothing for it")
	assert.Len(t, e.logs.FilterMessageSnippet("the id of a request of another op").All(), 1)
	repeat()
	require.Eventually(t, func() bool { return len(e.client.got()) == 3 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, e.client.got()[0], e.client.got()[2], "the first op's stored result")
	assert.Equal(t, int32(1), calls.Load())

	// After contract.RequestRememberSeconds the id is forgotten.
	e.clock.add(contract.RequestRememberSeconds*time.Second + time.Second)
	e.svc.sweep(t.Context())
	e.svc.mu.Lock()
	assert.Empty(t, e.svc.mods["photos"].seen)
	e.svc.mu.Unlock()
}

// TestRate: a module's bucket holds contract.RequestsPerSecond requests; past it a request is 429 rate_limited, and
// the bucket fills again with time.
func TestRate(t *testing.T) {
	var calls atomic.Int32
	e := start(t, echo(&calls))
	var batch1, batch2 []contract.Request
	for i := range contract.RequestsMaxBatch {
		batch1 = append(batch1, contract.Request{ID: id(i), Op: "test.echo"})
	}
	for i := contract.RequestsMaxBatch; i < contract.RequestsMaxBatch+8; i++ {
		batch2 = append(batch2, contract.Request{ID: id(i), Op: "test.echo"})
	}
	e.client.queue(batch1...)
	e.client.queue(batch2...)
	got := e.results(t, contract.RequestsMaxBatch+8)
	limited := 0
	for _, r := range got {
		if r.Status == 429 {
			assert.Equal(t, contract.RequestRateLimited, r.Error)
			limited++
		}
	}
	assert.Equal(t, contract.RequestsMaxBatch+8-contract.RequestsPerSecond, limited)
	assert.Equal(t, int32(contract.RequestsPerSecond), calls.Load())

	e.clock.add(time.Second)
	e.client.queue(contract.Request{ID: id(99), Op: "test.echo"})
	assert.Equal(t, 201, e.results(t, contract.RequestsMaxBatch+9)[id(99)].Status, "the bucket filled again")
}

// TestInFlight: at most contract.RequestsMaxInFlight requests of a module run at once; past that a request is 429
// rate_limited, and the module is not asked again until one is done.
func TestInFlight(t *testing.T) {
	release := make(chan struct{})
	var running atomic.Int32
	e := start(t, Op{Name: "test.hold", Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) {
		running.Add(1)
		<-release
		return 204, "", nil
	}})
	n := 0
	batch := func(size int) []contract.Request {
		var out []contract.Request
		for range size {
			out = append(out, contract.Request{ID: id(n), Op: "test.hold"})
			n++
		}
		return out
	}
	e.client.queue(batch(16)...)
	require.Eventually(t, func() bool { return running.Load() == 16 }, 5*time.Second, 5*time.Millisecond)
	e.clock.add(time.Second)
	e.client.queue(batch(14)...)
	require.Eventually(t, func() bool { return running.Load() == 30 }, 5*time.Second, 5*time.Millisecond)
	e.clock.add(time.Second)
	e.client.queue(batch(16)...)
	got := e.results(t, 14)
	for _, r := range got {
		assert.Equal(t, contract.RequestResult{Status: 429, Error: contract.RequestRateLimited}, r)
	}
	require.Eventually(t, func() bool { return running.Load() == contract.RequestsMaxInFlight }, 5*time.Second,
		5*time.Millisecond)
	polls := e.client.pollsOf("photos")
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, polls, e.client.pollsOf("photos"), "not asked while full")
	close(release)
	e.results(t, 14+contract.RequestsMaxInFlight)
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") > polls }, 5*time.Second, 5*time.Millisecond,
		"asked again once there is room")
}

// TestPostRetries: a result the module does not take is posted again RequestResultRetries times, then dropped.
func TestPostRetries(t *testing.T) {
	var calls atomic.Int32
	e := start(t, echo(&calls))
	e.client.mu.Lock()
	e.client.failPost = 2
	e.client.mu.Unlock()
	e.client.queue(contract.Request{ID: id(1), Op: "test.echo"})
	e.results(t, 1)
	e.client.mu.Lock()
	assert.Equal(t, 3, e.client.posts)
	e.client.failPost = 100
	e.client.mu.Unlock()
	e.client.queue(contract.Request{ID: id(2), Op: "test.echo"})
	require.Eventually(t, func() bool {
		return len(e.logs.FilterMessage("modreq: the module took no result; it is dropped").All()) == 1
	}, 5*time.Second, 5*time.Millisecond)
	e.client.mu.Lock()
	assert.Equal(t, 3+1+contract.RequestResultRetries, e.client.posts)
	e.client.mu.Unlock()
}

// TestPollsFollowTheRegistry: only a running module that declares requests is polled; a failing poll is tried again
// with backoff and logged once; a module that stops is no longer polled.
func TestPollsFollowTheRegistry(t *testing.T) {
	e := start(t)
	e.reg.put("plain", core.ModuleRunning, false)
	e.reg.put("stopped", core.ModuleStopped, true)
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= 3 }, 5*time.Second, 5*time.Millisecond)
	assert.Zero(t, e.client.pollsOf("plain"))
	assert.Zero(t, e.client.pollsOf("stopped"))

	e.client.mu.Lock()
	e.client.pollErr = errors.New("connection refused")
	e.client.mu.Unlock()
	before := e.client.pollsOf("photos")
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= before+3 }, 5*time.Second, 5*time.Millisecond)
	assert.Len(t, e.logs.FilterMessageSnippet("do not answer").All(), 1, "logged once")
	e.client.mu.Lock()
	e.client.pollErr = nil
	e.client.mu.Unlock()
	require.Eventually(t, func() bool { return len(e.logs.FilterMessageSnippet("answer again").All()) == 1 },
		5*time.Second, 5*time.Millisecond)

	e.reg.put("photos", core.ModuleStopped, true)
	time.Sleep(100 * time.Millisecond)
	stopped := e.client.pollsOf("photos")
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, stopped, e.client.pollsOf("photos"), "a stopped module is not polled")
}

// TestUnreadableManifest: while the registry cannot read the module, nothing of what it hands out is taken or
// answered (the module keeps its queue), it is asked again as after a failed poll, and the warning goes through the
// module's log limit. Once the registry reads it again, the request it hands out again runs.
func TestUnreadableManifest(t *testing.T) {
	var calls atomic.Int32
	e := start(t, echo(&calls))
	require.Eventually(t, func() bool { return e.client.pollsOf("photos") >= 1 }, 5*time.Second, 5*time.Millisecond)
	e.reg.mu.Lock()
	e.reg.fail = errors.New("store down")
	e.reg.mu.Unlock()
	queued := func() int {
		e.client.mu.Lock()
		defer e.client.mu.Unlock()
		return len(e.client.batches["photos"])
	}
	for range 8 { // the module hands it out on every poll until it has a result
		e.client.queue(contract.Request{ID: id(1), Op: "test.echo"})
	}
	require.Eventually(t, func() bool { return queued() == 0 }, 5*time.Second, 5*time.Millisecond)
	assert.Empty(t, e.client.got(), "nothing is answered")
	assert.Zero(t, calls.Load())
	warned := e.logs.FilterMessageSnippet("cannot read the module's manifest").Len()
	assert.Positive(t, warned)
	assert.LessOrEqual(t, warned, logBurst, "through the module's log limit (the clock stands still)")

	e.reg.mu.Lock()
	e.reg.fail = nil
	e.reg.mu.Unlock()
	e.client.queue(contract.Request{ID: id(1), Op: "test.echo"})
	assert.Equal(t, 201, e.results(t, 1)[id(1)].Status)
	assert.Equal(t, int32(1), calls.Load())
}

func TestNewRefusesBadOps(t *testing.T) {
	d := Deps{Registry: &fakeRegistry{}, Modules: newFakeClient()}
	h := func(context.Context, Ref, json.RawMessage) (int, string, any) { return 204, "", nil }
	_, err := New(d, Options{}, Op{Name: "live.create", Handler: h}, Op{Name: "live.create", Handler: h})
	assert.Error(t, err, "twice")
	_, err = New(d, Options{}, Op{Name: "create", Handler: h})
	assert.Error(t, err, "no dot")
	_, err = New(d, Options{}, Op{Name: "live.create"})
	assert.Error(t, err, "no handler")
	_, err = New(Deps{}, Options{})
	assert.Error(t, err)
	s, err := New(d, Options{}, Op{Name: "live.create", Handler: h}, Op{Name: "workers.create", Handler: h})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"live.create", "workers.create"}, s.Ops())
}
