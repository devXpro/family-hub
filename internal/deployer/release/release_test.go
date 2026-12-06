package release

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/source"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	c1 = "1111111111111111111111111111111111111111"
	c2 = "2222222222222222222222222222222222222222"
	c3 = "3333333333333333333333333333333333333333"
	c9 = "9999999999999999999999999999999999999999"
)

// fakeLister answers Releases from what it is told, counts the reads, and can hold them at a gate.
type fakeLister struct {
	mu      sync.Mutex
	answer  map[string]source.Releases // by repo
	err     error
	reads   int
	dsts    []string
	gate    chan struct{} // reads wait for it, if set
	started chan string   // gets the repo of every read, if set
	active  int
	most    int // the most reads at once
}

func (f *fakeLister) Releases(ctx context.Context, repo allow.Repo, dst string, _ io.Writer) (source.Releases, error) {
	f.mu.Lock()
	f.reads++
	f.dsts = append(f.dsts, dst)
	f.active++
	f.most = max(f.most, f.active)
	gate, started := f.gate, f.started
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	if started != nil {
		started <- repo.String()
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return source.Releases{}, ctx.Err()
		}
	}
	if _, err := os.Stat(filepath.Dir(dst)); err != nil {
		return source.Releases{}, err // the checker made the directory
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.answer[repo.String()], f.err
}

func (f *fakeLister) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

type fakeAllow map[string][]string

func (a fakeAllow) Refs(r allow.Repo) ([]string, error) {
	if refs, ok := a["*error*"]; ok {
		return nil, errors.New(refs[0])
	}
	return a[r.String()], nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

const tasks = "github.com/example/tasks"

func tag(t *testing.T, name, commit string) source.Release {
	t.Helper()
	v, ok := source.ReleaseTag(name)
	require.True(t, ok, name)
	return source.Release{Tag: name, Version: v, Commit: commit}
}

func module(repo, commit, version, recorded string) deployapi.ModuleInfo {
	return deployapi.ModuleInfo{ID: "tasks", Repo: repo, Commit: commit, Tag: recorded,
		Manifest: contract.Manifest{ID: "tasks", Version: version}}
}

type harness struct {
	t     *testing.T
	list  *fakeLister
	allow fakeAllow
	clock *clock
	work  string
	c     *Checker
	logs  *observer.ObservedLogs
}

func newHarness(t *testing.T, rel source.Releases) *harness {
	t.Helper()
	h := &harness{t: t, list: &fakeLister{answer: map[string]source.Releases{tasks: rel}},
		allow: fakeAllow{tasks: {"main"}}, clock: &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)},
		work: filepath.Join(t.TempDir(), "work")}
	zc, logs := observer.New(zap.DebugLevel)
	h.logs = logs
	h.c = New(Config{WorkDir: h.work}, h.list, h.allow, zap.New(zc), h.clock.now)
	t.Cleanup(h.c.Close)
	return h
}

func (h *harness) check(m deployapi.ModuleInfo, refresh bool) deployapi.Release {
	h.t.Helper()
	return h.c.Check(h.t.Context(), m, refresh)
}

func TestStates(t *testing.T) {
	url := func(tag string) string { return "https://github.com/example/tasks/releases/tag/" + tag }
	tests := []struct {
		name       string
		installed  deployapi.ModuleInfo
		rel        func(t *testing.T) source.Releases
		state      string
		update     bool
		installTag string
		latest     *deployapi.ReleaseRef
	}{
		{
			name:      "an update: v1.0.0 → v1.1.0",
			installed: module(tasks, c1, "1.0.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2), tag(t, "v1.0.0", c1)}, Branch: "main", Head: c2}
			},
			state: deployapi.ReleaseUpdate, update: true, installTag: "v1.0.0",
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0", URL: url("v1.1.0")},
		},
		{
			name:      "the latest release runs",
			installed: module(tasks, c2, "1.1.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2), tag(t, "v1.0.0", c1)}, Branch: "main", Head: c2}
			},
			state: deployapi.ReleaseLatest, installTag: "v1.1.0",
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0", URL: url("v1.1.0")},
		},
		{
			name:      "the recorded tag wins over another one at the commit",
			installed: module(tasks, c2, "1.1.0", "v1.1.0"),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.1", c2), tag(t, "v1.1.0", c2)}, Branch: "main", Head: c2}
			},
			state: deployapi.ReleaseLatest, installTag: "v1.1.0",
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.1", Version: "1.1.1", URL: url("v1.1.1")},
		},
		{
			name:      "without a recorded tag, the highest one at the commit",
			installed: module(tasks, c2, "1.1.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.1", c2), tag(t, "v1.1.0", c2)}, Branch: "main", Head: c2}
			},
			state: deployapi.ReleaseLatest, installTag: "v1.1.1",
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.1", Version: "1.1.1", URL: url("v1.1.1")},
		},
		{
			name:      "photos: main went on past the release, untagged",
			installed: module(tasks, c1, "0.2.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v0.2.0", c1)}, Branch: "main", Head: c3}
			},
			state: deployapi.ReleaseLatest, installTag: "v0.2.0",
			latest: &deployapi.ReleaseRef{Commit: c1, Tag: "v0.2.0", Version: "0.2.0", URL: url("v0.2.0")},
		},
		{
			name:      "school: an installed version that is no semver, so the commit decides",
			installed: module(tasks, c9, "1.0.0-hub", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}, Branch: "main", Head: c2}
			},
			state: deployapi.ReleaseUpdate, update: true,
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0", URL: url("v1.1.0")},
		},
		{
			name:      "a lower release is never offered",
			installed: module(tasks, c9, "2.0.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}, Branch: "main", Head: c9}
			},
			state:  deployapi.ReleaseLatest,
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0", URL: url("v1.1.0")},
		},
		{
			name:      "the same version at another commit is no update",
			installed: module(tasks, c9, "1.1.0", ""),
			rel: func(t *testing.T) source.Releases {
				return source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}, Branch: "main", Head: c9}
			},
			state:  deployapi.ReleaseLatest,
			latest: &deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0", URL: url("v1.1.0")},
		},
		{
			name:      "no release tags: the branch went on",
			installed: module(tasks, c1, "1.0.0", ""),
			rel:       func(*testing.T) source.Releases { return source.Releases{Branch: "main", Head: c3} },
			state:     deployapi.ReleaseNoReleases,
			update:    true,
			latest:    &deployapi.ReleaseRef{Commit: c3, Branch: "main"},
		},
		{
			name:      "no release tags: the head runs",
			installed: module(tasks, c3, "1.0.0", ""),
			rel:       func(*testing.T) source.Releases { return source.Releases{Branch: "main", Head: c3} },
			state:     deployapi.ReleaseNoReleases,
			latest:    &deployapi.ReleaseRef{Commit: c3, Branch: "main"},
		},
		{
			name:      "no release tags and no allowed branch",
			installed: module(tasks, c3, "1.0.0", ""),
			rel:       func(*testing.T) source.Releases { return source.Releases{} },
			state:     deployapi.ReleaseUnknown,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.rel(t))
			got := h.check(tt.installed, false)
			assert.Equal(t, tt.state, got.State, got.Message)
			assert.Equal(t, tt.update, got.Update)
			assert.Equal(t, "tasks", got.Module)
			assert.Equal(t, deployapi.ReleaseRef{Commit: tt.installed.Commit, Tag: tt.installTag,
				Version: tt.installed.Manifest.Version}, got.Installed)
			assert.Equal(t, tt.latest, got.Latest)
			assert.Equal(t, h.clock.now(), got.CheckedAt)
			if tt.state == deployapi.ReleaseUnknown {
				assert.NotEmpty(t, got.Message)
			} else {
				assert.Empty(t, got.Message)
			}
		})
	}
}

func TestReleasePageOnlyOnGitHub(t *testing.T) {
	h := newHarness(t, source.Releases{})
	h.list.answer["gitlab.com/example/tasks"] = source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}}
	h.allow["gitlab.com/example/tasks"] = []string{"main"}
	got := h.check(module("gitlab.com/example/tasks", c1, "1.0.0", ""), false)
	require.Equal(t, deployapi.ReleaseUpdate, got.State)
	assert.Empty(t, got.Latest.URL)
}

func TestUnknown(t *testing.T) {
	h := newHarness(t, source.Releases{})
	h.list.err = errors.New("git clone: exit status 128: fatal: unable to access 'https://github.com/example/tasks.git/': " +
		strings.Repeat("x", 400))
	got := h.check(module(tasks, c1, "1.0.0", "v1.0.0"), false)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.False(t, got.Update)
	assert.Nil(t, got.Latest)
	assert.Equal(t, deployapi.ReleaseRef{Commit: c1, Tag: "v1.0.0", Version: "1.0.0"}, got.Installed)
	assert.Contains(t, got.Message, "unable to access")
	assert.LessOrEqual(t, len(got.Message), maxMessage+3)
	assert.Equal(t, 1, h.logs.FilterMessage("a release check failed").Len())

	h.allow[tasks] = nil
	got = h.check(module(tasks, c1, "1.0.0", ""), false)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.Contains(t, got.Message, "does not grant github.com/example/tasks")

	got = h.check(module("file:///srv/x", c1, "1.0.0", ""), false)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)

	h.allow["*error*"] = []string{"allowlist: damaged"}
	got = h.check(module(tasks, c1, "1.0.0", ""), false)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.Contains(t, got.Message, "damaged")
	assert.Equal(t, 1, h.list.count(), "nothing that is not granted is read")
}

func TestCache(t *testing.T) {
	h := newHarness(t, source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}})
	m := module(tasks, c1, "1.0.0", "")
	first := h.check(m, false)
	require.Equal(t, deployapi.ReleaseUpdate, first.State)
	assert.Equal(t, 1, h.list.count())

	h.clock.add(30 * time.Second)
	assert.Equal(t, first, h.check(m, false), "within a minute the read is kept")
	assert.Equal(t, 1, h.list.count())

	// The installed version is the record's, not the cache's: after the update the same read says latest.
	got := h.check(module(tasks, c2, "1.1.0", "v1.1.0"), false)
	assert.Equal(t, deployapi.ReleaseLatest, got.State)
	assert.Equal(t, 1, h.list.count())

	h.clock.add(31 * time.Second)
	h.check(m, false)
	assert.Equal(t, 2, h.list.count(), "an old read is done again")

	h.clock.add(2 * time.Second)
	h.check(m, true)
	assert.Equal(t, 2, h.list.count(), "a refresh seconds after a read takes it")
	h.clock.add(4 * time.Second)
	h.check(m, true)
	assert.Equal(t, 3, h.list.count(), "a refresh reads again")

	h.allow[tasks] = []string{"main", "stable"}
	h.check(m, false)
	assert.Equal(t, 4, h.list.count(), "other refs, another read")

	other := m
	other.ID = "photos"
	h.check(other, false)
	assert.Equal(t, 5, h.list.count(), "one read per module")

	h.list.err = errors.New("github is down")
	h.clock.add(time.Minute)
	assert.Equal(t, deployapi.ReleaseUnknown, h.check(m, false).State)
	assert.Equal(t, deployapi.ReleaseUnknown, h.check(m, false).State, "a failure is kept too")
	assert.Equal(t, 6, h.list.count())
	h.list.err = nil
	h.clock.add(minRefresh)
	assert.Equal(t, deployapi.ReleaseUpdate, h.check(m, true).State, "a refresh after a failure reads again")
	assert.Equal(t, 7, h.list.count())
}

// Checks that come while a read runs share it.
func TestChecksShareARead(t *testing.T) {
	h := newHarness(t, source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}})
	h.list.gate, h.list.started = make(chan struct{}), make(chan string, 4)
	m := module(tasks, c1, "1.0.0", "")
	results := make(chan deployapi.Release, 3)
	for range 3 {
		go func() { results <- h.c.Check(t.Context(), m, true) }()
	}
	<-h.list.started
	close(h.list.gate)
	for range 3 {
		assert.Equal(t, deployapi.ReleaseUpdate, (<-results).State)
	}
	assert.Equal(t, 1, h.list.count())
}

// A check whose caller gives up answers unknown; the read goes on and serves the next check.
func TestACanceledCheckLeavesTheRead(t *testing.T) {
	h := newHarness(t, source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}})
	h.list.gate, h.list.started = make(chan struct{}), make(chan string, 1)
	m := module(tasks, c1, "1.0.0", "")
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan deployapi.Release, 1)
	go func() { results <- h.c.Check(ctx, m, false) }()
	<-h.list.started
	cancel()
	got := <-results
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.Contains(t, got.Message, "context canceled")

	close(h.list.gate)
	assert.Equal(t, deployapi.ReleaseUpdate, h.check(m, false).State)
	assert.Equal(t, 1, h.list.count())
}

func TestCloseStopsTheReads(t *testing.T) {
	h := newHarness(t, source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}})
	h.list.gate, h.list.started = make(chan struct{}), make(chan string, 1)
	m := module(tasks, c1, "1.0.0", "")
	results := make(chan deployapi.Release, 1)
	go func() { results <- h.c.Check(t.Context(), m, false) }()
	<-h.list.started
	h.c.Close()
	got := <-results
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.Contains(t, got.Message, "context canceled")

	h.clock.add(time.Hour)
	got = h.check(m, false)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State)
	assert.Contains(t, got.Message, "stopping")
	assert.Equal(t, 1, h.list.count())
}

// At most maxReads repos are read at once; each read has a directory of its own, removed afterwards.
func TestReadsAreBoundedAndCleanedUp(t *testing.T) {
	h := newHarness(t, source.Releases{Tags: []source.Release{tag(t, "v1.1.0", c2)}})
	h.list.gate, h.list.started = make(chan struct{}), make(chan string, 8)
	ids := []string{"a", "b", "c", "d"}
	results := make(chan deployapi.Release, len(ids))
	for _, id := range ids {
		m := module(tasks, c1, "1.0.0", "")
		m.ID = id
		go func() { results <- h.c.Check(t.Context(), m, false) }()
	}
	<-h.list.started
	<-h.list.started
	select {
	case <-h.list.started:
		t.Fatal("a third read started while two ran")
	case <-time.After(100 * time.Millisecond):
	}
	close(h.list.gate)
	for range ids {
		assert.Equal(t, deployapi.ReleaseUpdate, (<-results).State)
	}
	assert.Equal(t, maxReads, h.list.most)
	for _, dst := range h.list.dsts {
		assert.Equal(t, h.work, filepath.Dir(filepath.Dir(dst)))
		assert.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(dst)), WorkPrefix), dst)
	}
	entries, err := os.ReadDir(h.work)
	require.NoError(t, err)
	assert.Empty(t, entries, "every read's directory is removed")
}
