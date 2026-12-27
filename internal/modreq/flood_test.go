package modreq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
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

// floodClient is a compromised module (SR1 H3): every poll answers at once with a full batch, of fresh ids or of the
// same ones, and its result posts are slow and may fail.
type floodClient struct {
	fresh     bool
	postDelay time.Duration
	postFails bool

	polls, posts, inPost, maxInPost, next atomic.Int64
}

func (f *floodClient) Requests(context.Context, core.ModuleID, int) (contract.Requests, error) {
	f.polls.Add(1)
	reqs := make([]contract.Request, contract.RequestsMaxBatch)
	for i := range reqs {
		n := int64(i)
		if f.fresh {
			n = f.next.Add(1)
		}
		reqs[i] = contract.Request{ID: fmt.Sprintf("r-%016x", n), Op: "test.fast"}
	}
	return contract.Requests{Requests: reqs}, nil
}

func (f *floodClient) RequestResult(ctx context.Context, _ core.ModuleID, _ string, _ contract.RequestResult) error {
	f.posts.Add(1)
	cur := f.inPost.Add(1)
	defer f.inPost.Add(-1)
	for {
		top := f.maxInPost.Load()
		if cur <= top || f.maxInPost.CompareAndSwap(top, cur) {
			break
		}
	}
	t := time.NewTimer(f.postDelay)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	if f.postFails {
		return errors.New("the module is slow and refuses")
	}
	return nil
}

// flood runs the service against client for d with the real clock and reports the peak of goroutines over the start
// and the module's log lines. With regErr the registry lists the module but cannot read it.
func flood(t *testing.T, client *floodClient, d time.Duration, regErr error) (svc *Service, goroutines int, lines int) {
	t.Helper()
	reg := &fakeRegistry{mods: map[core.ModuleID]core.Module{}, fail: regErr}
	reg.put("photos", core.ModuleRunning, true)
	obs, logs := observer.New(zapcore.DebugLevel)
	svc, err := New(Deps{Registry: reg, Modules: client, Log: zap.New(obs)}, Options{SyncEvery: 20 * time.Millisecond,
		ResultBackoff: 50 * time.Millisecond}, Op{Name: "test.fast",
		Handler: func(context.Context, Ref, json.RawMessage) (int, string, any) { return 204, "", nil }})
	require.NoError(t, err)
	base := runtime.NumGoroutine()
	require.NoError(t, svc.OnStart(t.Context()))
	end := time.Now().Add(d)
	peak := 0
	for time.Now().Before(end) {
		peak = max(peak, runtime.NumGoroutine()-base)
		time.Sleep(10 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, svc.OnStop(ctx))
	for _, l := range logs.All() {
		if l.Level >= zapcore.InfoLevel {
			lines++
		}
	}
	return svc, peak, lines
}

// TestFloodIsBounded (SR1 H3): a module that answers every poll at once with 16 fresh ids, and posts that are slow and
// fail, costs the hub a bounded amount of work: about one poll a second past its bucket, its accepted rate, at most
// maxPosting posts at once, a bounded memory of ids, goroutines and log lines (it was about 950,000 posts and remembered
// ids a second).
func TestFloodIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for seconds")
	}
	const d = 3 * time.Second
	c := &floodClient{fresh: true, postDelay: 200 * time.Millisecond, postFails: true}
	svc, goroutines, lines := flood(t, c, d, nil)
	t.Logf("in %v: %d polls, %d result posts (at most %d at once), %d goroutines over the start, %d log lines",
		d, c.polls.Load(), c.posts.Load(), c.maxInPost.Load(), goroutines, lines)
	secs := d.Seconds()
	assert.LessOrEqual(t, float64(c.polls.Load()), 3*secs+3, "past its bucket a module is polled about once a second")
	assert.LessOrEqual(t, c.maxInPost.Load(), int64(maxPosting), "posts in flight are bounded")
	assert.LessOrEqual(t, float64(c.posts.Load()), float64(maxPosting)*(contract.RequestResultRetries+1)*secs,
		"posts are bounded")
	assert.Less(t, goroutines, 2*maxPosting+contract.RequestsMaxInFlight+20, "goroutines are bounded")
	assert.Less(t, float64(lines), logBurst+secs/logEvery.Seconds()+5, "log lines are bounded")
	svc.mu.Lock()
	remembered := len(svc.mods["photos"].seen)
	svc.mu.Unlock()
	assert.LessOrEqual(t, float64(remembered), contract.RequestsPerSecond*(secs+1),
		"only what the bucket let in is remembered")
}

// TestFloodOfRepeatsIsBounded (SR1 H3): a module that hands the same 16 answered ids out at once, again and again, gets
// each result again at most once per RepostEvery (it was about 1,600,000 posts a second).
func TestFloodOfRepeatsIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for seconds")
	}
	const d = 3 * time.Second
	c := &floodClient{}
	_, goroutines, lines := flood(t, c, d, nil)
	t.Logf("in %v: %d polls, %d result posts, %d goroutines over the start, %d log lines", d, c.polls.Load(),
		c.posts.Load(), goroutines, lines)
	assert.LessOrEqual(t, c.posts.Load(), int64(contract.RequestsMaxBatch), "each id's result once")
	assert.LessOrEqual(t, float64(c.polls.Load()), 3*d.Seconds()+3)
	assert.Less(t, goroutines, 2*maxPosting+contract.RequestsMaxInFlight+20)
}

// TestFloodWithAFailingRegistryIsBounded (SR2 L1): while the registry cannot read the flooding module, the hub posts
// it nothing and asks it again only as after failed polls, with its warnings through the module's log limit (it was
// about 71,000 polls, 1.1 million posts and 71,000 log lines a second).
func TestFloodWithAFailingRegistryIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for seconds")
	}
	const d = 3 * time.Second
	c := &floodClient{fresh: true}
	_, goroutines, lines := flood(t, c, d, errors.New("store down"))
	t.Logf("in %v: %d polls, %d result posts, %d goroutines over the start, %d log lines", d, c.polls.Load(),
		c.posts.Load(), goroutines, lines)
	assert.Zero(t, c.posts.Load(), "nothing is answered")
	assert.LessOrEqual(t, c.polls.Load(), int64(4), "asked again after 1 s, then 2 s")
	assert.Less(t, goroutines, 20)
	assert.LessOrEqual(t, float64(lines), logBurst+d.Seconds()/logEvery.Seconds()+1, "log lines are bounded")
}
