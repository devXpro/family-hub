package jobs

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/source"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	c1 = "1111111111111111111111111111111111111111"
	c2 = "2222222222222222222222222222222222222222"
	c3 = "3333333333333333333333333333333333333333"
)

func manifestYAML(id string, secrets ...string) string {
	m := fmt.Sprintf(`contract: 1
id: %s
name: Hello
description: A test module.
version: "1.0.0"
http:
  port: 8080
  health: /healthz
  mcp: /mcp
tools:
  - name: note_list
    title: List notes
    access: read
`, id)
	if len(secrets) > 0 {
		m += "secrets:\n"
		for _, s := range secrets {
			m += "  - " + s + "\n"
		}
	}
	return m
}

// fakeFetcher writes a module checkout: the manifest of id at commit (or what files says) and a Dockerfile.
type fakeFetcher struct {
	mu      sync.Mutex
	id      string
	secrets []string
	version string            // the manifest's version; "1.0.0" when empty
	tags    map[string]string // release tag -> the commit it names; any other ref is its own commit
	files   map[string]string // overrides
	err     error
	fetched []string // the refs asked for
	dir     string   // the module path the files go under

	ungranted map[string]bool // commits that Granted refuses: no allowed ref reaches them any more
	grantErr  error           // what Granted answers for any other commit, e.g. the git host being down
	granted   []string        // the commits Granted was asked about
}

func (f *fakeFetcher) Granted(_ context.Context, _ allow.Repo, commit, _ string, _ io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.granted = append(f.granted, commit)
	if f.ungranted[commit] {
		return fmt.Errorf("%w: commit %s is not reachable from an allowed ref", source.ErrNoRef, commit)
	}
	return f.grantErr
}

func (f *fakeFetcher) Fetch(_ context.Context, _ allow.Repo, ref, dst string, log io.Writer) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetched = append(f.fetched, ref)
	if f.err != nil {
		return "", f.err
	}
	manifest := manifestYAML(f.id, f.secrets...)
	if f.version != "" {
		manifest = strings.Replace(manifest, `version: "1.0.0"`, fmt.Sprintf("version: %q", f.version), 1)
	}
	files := map[string]string{
		contract.ManifestFile: manifest,
		"Dockerfile":          "FROM alpine:3.21\nUSER 1000\nEXPOSE 8080\n",
	}
	for k, v := range f.files {
		files[k] = v
	}
	for p, body := range files {
		full := filepath.Join(dst, f.dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			return "", err
		}
	}
	_, _ = fmt.Fprintf(log, "fetched %s\n", ref)
	if commit, ok := f.tags[ref]; ok {
		return commit, nil
	}
	return ref, nil
}

type fakeBuilder struct {
	mu       sync.Mutex
	built    []string
	contexts []string        // the build context of every build, in order
	images   map[string]bool // tags in the image store
	made     map[string]int  // tag -> the build (1 for the first) whose image it names
	checked  []string        // the tags CheckImage looked at
	buildErr error
	problems []deployapi.Problem
	pruned   [][]string
}

func (b *fakeBuilder) Build(_ context.Context, req build.Request, log io.Writer) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buildErr != nil {
		return "", b.buildErr
	}
	tag := build.Tag(req.Module, req.Commit)
	b.built = append(b.built, tag)
	b.contexts = append(b.contexts, req.Context)
	if b.images == nil {
		b.images = map[string]bool{}
	}
	if b.made == nil {
		b.made = map[string]int{}
	}
	b.images[req.Image()] = true
	b.made[req.Image()] = len(b.built)
	_, _ = fmt.Fprintf(log, "#1 built %s\n", tag)
	return req.Image(), nil
}

func (b *fakeBuilder) CheckImage(_ context.Context, req build.Request, _ int) ([]deployapi.Problem, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checked = append(b.checked, req.Image())
	return b.problems, nil
}

func (b *fakeBuilder) Promote(_ context.Context, req build.Request) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.images[req.Image()] {
		return fmt.Errorf("no image %s", req.Image())
	}
	tag := build.Tag(req.Module, req.Commit)
	b.images[tag], b.made[tag] = true, b.made[req.Image()]
	return nil
}

func (b *fakeBuilder) Discard(_ context.Context, req build.Request) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.Stage != "" {
		delete(b.images, req.Image())
		delete(b.made, req.Image())
	}
	return nil
}

// tags returns the tags in the image store, sorted.
func (b *fakeBuilder) tags() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Sorted(maps.Keys(b.images))
}

// madeBy returns the build whose image tag names; 0 for none.
func (b *fakeBuilder) madeBy(tag string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.made[tag]
}

func (b *fakeBuilder) Exists(_ context.Context, module, commit string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.images[build.Tag(module, commit)], nil
}

func (b *fakeBuilder) Prune(_ context.Context, _ string, keep ...string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruned = append(b.pruned, keep)
	return nil
}

type fakeAllow struct{ ok bool }

func (a fakeAllow) Allowed(allow.Repo) (bool, error) { return a.ok, nil }
func (a fakeAllow) List() ([]string, error)          { return []string{"github.com/example/*"}, nil }

type fakePlanner struct{}

func (fakePlanner) Plan(context.Context, deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	return deployapi.PlanResponse{Allowed: true, Commit: c1}, nil
}

// fakeRuntime records calls and keeps which commit of each module runs.
type fakeRuntime struct {
	mu           sync.Mutex
	calls        []string
	running      map[string]string
	secrets      map[string]map[string]string
	reconcileErr []error // consumed one per call
	sandboxErr   error
	sandboxLog   string
	swapErr      error
	swapRestores bool
	swapEntered  chan struct{} // gets a value when Swap starts, if set
	swapGate     chan struct{} // Swap waits for it, if set
	startErr     error
	sandboxGate  chan struct{}   // Sandbox waits for it, if set
	crashing     map[string]bool // what Crashing answers
	fwDown       error           // what FirewallDown answers
	removed      []Spec          // the specs Remove was called with
	sandboxed    []string        // the image of every sandbox run
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{running: map[string]string{}, secrets: map[string]map[string]string{}}
}

func (f *fakeRuntime) record(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeRuntime) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeRuntime) Running(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[id]
}

func (f *fakeRuntime) Reconcile(_ context.Context, ms []Spec) error {
	ids := make([]string, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	f.record("reconcile [%s]", strings.Join(ids, " "))
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reconcileErr) > 0 {
		err := f.reconcileErr[0]
		f.reconcileErr = f.reconcileErr[1:]
		return err
	}
	return nil
}

func (f *fakeRuntime) Sandbox(_ context.Context, m Spec, log Log) error {
	f.record("sandbox %s %s", m.ID, m.Commit[:4])
	f.mu.Lock()
	f.sandboxed = append(f.sandboxed, m.Image)
	f.mu.Unlock()
	if f.sandboxGate != nil {
		<-f.sandboxGate
	}
	if f.sandboxLog != "" {
		_, _ = io.WriteString(log, f.sandboxLog)
	}
	return f.sandboxErr
}

func (f *fakeRuntime) Swap(ctx context.Context, cur *Spec, next Spec, _ Log) (bool, error) {
	from := "-"
	if cur != nil {
		from = cur.Commit[:4]
	}
	f.record("swap %s %s>%s", next.ID, from, next.Commit[:4])
	if f.swapEntered != nil {
		f.swapEntered <- struct{}{}
	}
	if f.swapGate != nil {
		select {
		case <-f.swapGate:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.swapErr != nil {
		if f.swapRestores && cur != nil {
			f.running[next.ID] = cur.Commit
		} else {
			delete(f.running, next.ID)
		}
		return f.swapRestores && cur != nil, f.swapErr
	}
	f.running[next.ID] = next.Commit
	return false, nil
}

func (f *fakeRuntime) Start(_ context.Context, m Spec) error {
	f.record("start %s %s", m.ID, m.Commit[:4])
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	f.running[m.ID] = m.Commit
	return nil
}

func (f *fakeRuntime) Stop(_ context.Context, m Spec) error {
	f.record("stop %s", m.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, m.ID)
	return nil
}

func (f *fakeRuntime) Remove(_ context.Context, m Spec, wipe bool) error {
	f.record("remove %s wipe=%t", m.ID, wipe)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, m)
	delete(f.running, m.ID)
	return nil
}

func (f *fakeRuntime) Crashing(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.crashing[id]
}

func (f *fakeRuntime) FirewallDown() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fwDown
}

func (f *fakeRuntime) setFirewallDown(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fwDown = err
}

func (f *fakeRuntime) setCrashing(ids map[string]bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.crashing == nil {
		f.crashing = map[string]bool{}
	}
	maps.Copy(f.crashing, ids)
}

func (f *fakeRuntime) lastRemoved() Spec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.removed[len(f.removed)-1]
}

var _ CrashReporter = (*fakeRuntime)(nil)

func (f *fakeRuntime) SetSecrets(_ context.Context, m Spec, values map[string]string) error {
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range values {
			if !yield(k) {
				return
			}
		}
	})
	f.record("secrets %s %s", m.ID, strings.Join(names, ","))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.secrets[m.ID] == nil {
		f.secrets[m.ID] = map[string]string{}
	}
	for k, v := range values {
		f.secrets[m.ID][k] = v
	}
	return nil
}

// harness is a Runner over fakes in a temporary stack folder.
type harness struct {
	t       *testing.T
	dir     string
	r       *Runner
	rt      *fakeRuntime
	fetch   *fakeFetcher
	builder *fakeBuilder
	allow   *fakeAllow
	done    chan deployapi.Job
	logs    *observer.ObservedLogs
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, dir: t.TempDir(), rt: newFakeRuntime(), fetch: &fakeFetcher{id: "hello"},
		builder: &fakeBuilder{}, allow: &fakeAllow{ok: true}}
	return h
}

func (h *harness) config() Config {
	return Config{
		StateFile: filepath.Join(h.dir, "data", "deployer", "state.json"),
		JobsDir:   filepath.Join(h.dir, "data", "deployer", "jobs"),
		WorkDir:   filepath.Join(h.dir, "data", "deployer", "work"),
	}
}

// open starts a Runner; boot jobs, if any, are waited for with h.wait.
func (h *harness) open() *Runner {
	h.t.Helper()
	zc, logs := observer.New(zap.DebugLevel)
	h.logs = logs
	h.done = make(chan deployapi.Job, 64)
	h.r = New(h.config(), Deps{
		Planner: fakePlanner{}, Fetcher: h.fetch, Builder: h.builder, Allow: h.allow, Runtime: h.rt,
		Log: zap.New(zc),
	})
	h.r.onFinish = func(j deployapi.Job) { h.done <- j }
	require.NoError(h.t, h.r.Open(h.t.Context()))
	h.t.Cleanup(func() { _ = h.r.Close(context.Background()) })
	return h.r
}

// wait returns the next job that finishes.
func (h *harness) wait() deployapi.Job {
	h.t.Helper()
	select {
	case j := <-h.done:
		return j
	case <-time.After(10 * time.Second):
		h.t.Fatal("no job finished")
		return deployapi.Job{}
	}
}

// run waits for the job j and returns its final record.
func (h *harness) run(j deployapi.Job, err error) deployapi.Job {
	h.t.Helper()
	require.NoError(h.t, err)
	for {
		got := h.wait()
		if got.ID == j.ID {
			return got
		}
	}
}

func (h *harness) deploy(commit string, secrets map[string]string) deployapi.Job {
	h.t.Helper()
	return h.run(h.r.Deploy("hello", deployapi.DeployRequest{
		Repo: "github.com/example/hello", Commit: commit, Path: "", Secrets: secrets,
	}))
}

func steps(j deployapi.Job) []string {
	out := make([]string, 0, len(j.Steps))
	for _, s := range j.Steps {
		out = append(out, s.Name+"="+s.State)
	}
	return out
}
