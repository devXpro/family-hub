//go:build integration

package e2e

// End to end: a module updates by its release tags. The hub's real deployer client talks to a deployer run
// in this process (its API on a unix socket, the jobs runner, the planner, the release check and the real git
// fetcher over local fixture repos with annotated tags); only the image build and the containers are stand-ins.
// The walk: v1.0.0 installed → v1.1.0 offered → deployed → the latest; the installed commit refused; a tag whose
// manifest says another version offered but refused; a tag on an unlisted branch never offered.

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/release"
	"github.com/devXpro/family-hub/internal/deployer/source"
)

const notesRepo = "github.com/example/notes"

// releaseRepo is a fixture repo, github.com/example/notes under root, written by a git that ignores the developer's
// configuration.
type releaseRepo struct {
	t    *testing.T
	dir  string
	home string
}

func newReleaseRepo(t *testing.T, root string) *releaseRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := &releaseRepo{t: t, dir: filepath.Join(root, notesRepo), home: t.TempDir()}
	require.NoError(t, os.MkdirAll(r.dir, 0o750))
	r.git("init", "-q", "-b", "main")
	r.git("config", "uploadpack.allowFilter", "true")
	return r
}

func (r *releaseRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...) //nolint:gosec // the test's own fixture commands
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.com", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	require.NoError(r.t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// commit commits examples/hello's module as "notes" at version (and extra files), and returns the commit.
func (r *releaseRepo) commit(version string, extra map[string]string) string {
	r.t.Helper()
	manifest, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", contractManifest))
	require.NoError(r.t, err)
	m := strings.Replace(string(manifest), "id: hello", "id: notes", 1)
	m = strings.Replace(m, `version: "1.0.0"`, `version: "`+version+`"`, 1)
	dockerfile, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", "Dockerfile"))
	require.NoError(r.t, err)
	files := map[string]string{contractManifest: m, "Dockerfile": string(dockerfile)}
	for k, v := range extra {
		files[k] = v
	}
	for name, body := range files {
		require.NoError(r.t, os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o600))
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "version "+version)
	return r.git("rev-parse", "HEAD")
}

func (r *releaseRepo) tag(name string) { r.git("tag", "-a", "-m", "release "+name, name) }

const contractManifest = "hub-module.yaml"

// stageBuilder stands in for the image builder: every build succeeds and is remembered.
type stageBuilder struct {
	mu     sync.Mutex
	images map[string]bool
}

func (b *stageBuilder) Build(_ context.Context, req build.Request, _ io.Writer) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tag := build.Tag(req.Module, req.Commit)
	b.images[tag] = true
	return tag, nil
}

func (b *stageBuilder) CheckImage(context.Context, build.Request, int) ([]deployapi.Problem, error) {
	return nil, nil
}

func (b *stageBuilder) Exists(_ context.Context, module, commit string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.images[build.Tag(module, commit)], nil
}

func (b *stageBuilder) Prune(context.Context, string, ...string) error { return nil }
func (b *stageBuilder) Promote(context.Context, build.Request) error   { return nil }
func (b *stageBuilder) Discard(context.Context, build.Request) error   { return nil }

// stageRuntime stands in for the containers: everything succeeds.
type stageRuntime struct{}

func (stageRuntime) Reconcile(context.Context, []jobs.Spec) error       { return nil }
func (stageRuntime) Sandbox(context.Context, jobs.Spec, jobs.Log) error { return nil }
func (stageRuntime) Swap(context.Context, *jobs.Spec, jobs.Spec, jobs.Log) (bool, error) {
	return false, nil
}
func (stageRuntime) Start(context.Context, jobs.Spec) error                         { return nil }
func (stageRuntime) Stop(context.Context, jobs.Spec) error                          { return nil }
func (stageRuntime) Remove(context.Context, jobs.Spec, bool) error                  { return nil }
func (stageRuntime) SetSecrets(context.Context, jobs.Spec, map[string]string) error { return nil }

// releaseClock is the release check's clock: the test moves it past the refresh guard.
type releaseClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *releaseClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *releaseClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// startDeployer runs the deployer in dir, for the hub's deploy.pub, on the socket dir/deployer.sock, over the fixture
// repos under root, and returns its state.json. It stops with the test.
func startDeployer(t *testing.T, dir, root, deployPub string, clock *releaseClock) string {
	t.Helper()
	data := filepath.Join(dir, "data", "deployer")
	work := filepath.Join(data, "work")
	file := allow.New(allow.Config{Path: filepath.Join(data, allow.FileName)})
	_, err := file.Add(notesRepo + "@main")
	require.NoError(t, err)

	log := zap.NewNop()
	fetcher := source.New(source.Config{}, file, source.WithFixtureRepos(root))
	checker := release.New(release.Config{WorkDir: work}, fetcher, file, log, clock.now)
	runner := jobs.New(jobs.Config{StateFile: filepath.Join(data, "state.json"), JobsDir: filepath.Join(data, "jobs"),
		WorkDir: work}, jobs.Deps{Planner: check.New(check.Config{WorkDir: work}, file, fetcher), Fetcher: fetcher,
		Builder: &stageBuilder{images: map[string]bool{}}, Allow: file, Runtime: stageRuntime{}, Releases: checker,
		Log: log})
	require.NoError(t, runner.Open(t.Context()))
	srv := api.New(api.Config{Socket: filepath.Join(dir, "deployer.sock"), SocketGID: -1, DeployPub: deployPub}, runner, log)
	require.NoError(t, srv.Start(t.Context()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
		_ = runner.Close(ctx)
		checker.Close()
	})
	return filepath.Join(data, "state.json")
}

func TestEndToEndReleases(t *testing.T) {
	root := t.TempDir()
	repo := newReleaseRepo(t, root)
	c1 := repo.commit("1.0.0", nil)
	repo.tag("v1.0.0")
	c2 := repo.commit("1.1.0", nil)
	repo.tag("v1.1.0")
	repo.commit("1.1.0", map[string]string{"README.md": "docs only, untagged"})

	// The deployer needs the hub's deploy.pub, which the hub makes with its graph: it starts in between.
	clock := &releaseClock{at: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	dir, err := os.MkdirTemp("/tmp", "fh-e2e-dep-") // macOS caps socket paths at 104 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var stateFile string
	h := startHubWith(t, map[string]string{"FH_DEPLOYER_SOCKET": filepath.Join(dir, "deployer.sock")}, fx.Options(),
		func(_ *hub, cfg config.Config) {
			stateFile = startDeployer(t, dir, root, filepath.Join(cfg.Identity().KeysDir(), "deploy.pub"), clock)
		})

	alice := h.browser()
	link0 := h.adminRun("setup-link")
	i := strings.Index(link0, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link0)
	token := strings.Fields(link0[i+len(h.url+"/setup#t="):])[0]
	alice.register(h.device(), token, "Alice", "Our family") // the passkey just made counts as a fresh step-up

	var allowlist struct {
		Patterns []string `json:"patterns"`
	}
	alice.json(http.MethodGet, "/api/admin/allowlist", nil, http.StatusOK, &allowlist)
	require.Equal(t, []string{notesRepo + "@main"}, allowlist.Patterns, "a release tag needs no entry of its own")

	// 1. v1.0.0 installed: planned by its tag, deployed with it.
	deployTag(t, alice, "v1.0.0", c1)
	waitModule(t, alice, c1, "v1.0.0")

	// 2. v1.1.0 offered, with its page on GitHub.
	rel := releaseOf(t, alice, "")
	assert.Equal(t, deployapi.ReleaseUpdate, rel.State, rel.Message)
	assert.True(t, rel.Update)
	assert.Equal(t, deployapi.ReleaseRef{Commit: c1, Tag: "v1.0.0", Version: "1.0.0"}, rel.Installed)
	require.NotNil(t, rel.Latest)
	assert.Equal(t, deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0",
		URL: "https://github.com/example/notes/releases/tag/v1.1.0"}, *rel.Latest, "the untagged head of main is no release")

	// 3. Deployed, it is the latest.
	deployTag(t, alice, "v1.1.0", c2)
	waitModule(t, alice, c2, "v1.1.0")
	rel = releaseOf(t, alice, "")
	assert.Equal(t, deployapi.ReleaseLatest, rel.State, rel.Message)
	assert.False(t, rel.Update)
	assert.Equal(t, "v1.1.0", rel.Installed.Tag)
	state, err := os.ReadFile(stateFile) //nolint:gosec // the test's own deployer state
	require.NoError(t, err)
	assert.Contains(t, string(state), `"tag": "v1.1.0"`, "the deployer recorded the tag")

	// 4. The installed commit is never deployed again.
	status, _, raw := alice.do(http.MethodPost, "/api/admin/modules/notes/deploy",
		map[string]any{"repo": notesRepo, "commit": c2, "tag": "v1.1.0"})
	assert.Equal(t, http.StatusConflict, status, "%s", raw)
	assert.Contains(t, string(raw), "already installed: notes runs commit "+c2[:12])

	// 5. A new tag whose manifest still says 1.1.0: "Check again" offers it, the plan and the deploy refuse it.
	c4 := repo.commit("1.1.0", map[string]string{"CHANGELOG.md": "1.2.0, forgot the manifest"})
	repo.tag("v1.2.0")
	repo.git("checkout", "-q", "-b", "feature")
	repo.commit("9.0.0", nil)
	repo.tag("v9.0.0") // on a branch the allowlist does not grant
	repo.git("checkout", "-q", "main")
	assert.Equal(t, deployapi.ReleaseLatest, releaseOf(t, alice, "").State, "the read of the last minute")
	clock.add(10 * time.Second)
	rel = releaseOf(t, alice, "?refresh=1")
	assert.Equal(t, deployapi.ReleaseUpdate, rel.State, rel.Message)
	require.NotNil(t, rel.Latest)
	assert.Equal(t, "v1.2.0", rel.Latest.Tag, "v9.0.0 on an unlisted branch is never offered")
	assert.Equal(t, c4, rel.Latest.Commit)

	var plan deployapi.PlanResponse
	alice.json(http.MethodPost, "/api/admin/modules/plan", map[string]string{"repo": notesRepo, "ref": "v1.2.0"},
		http.StatusOK, &plan)
	assert.Equal(t, c4, plan.Commit)
	require.Len(t, plan.Problems, 1)
	assert.Equal(t, deployapi.Problem{Code: "release.version", Fatal: true,
		Message: "tag v1.2.0 does not match the manifest version 1.1.0"}, plan.Problems[0])
	var job deployapi.Job
	alice.json(http.MethodPost, "/api/admin/modules/notes/deploy",
		map[string]any{"repo": notesRepo, "commit": c4, "tag": "v1.2.0"}, http.StatusOK, &job)
	job = finishJob(t, alice, job.ID)
	assert.Equal(t, deployapi.JobFailed, job.State)
	assert.Contains(t, job.LogTail, "tag v1.2.0 does not match the manifest version 1.1.0")
	waitModule(t, alice, c2, "v1.1.0") // still v1.1.0

	alice.json(http.MethodPost, "/api/admin/modules/plan", map[string]string{"repo": notesRepo, "ref": "v9.0.0"},
		http.StatusOK, &plan)
	require.Len(t, plan.Problems, 1)
	assert.Equal(t, "source.ref", plan.Problems[0].Code)
	assert.Contains(t, plan.Problems[0].Message, "not reachable from an allowed ref")
}

// deployTag plans ref, which must be a clean release tag at commit, deploys it and waits for the job.
func deployTag(t *testing.T, b *browser, ref, commit string) {
	t.Helper()
	var plan deployapi.PlanResponse
	b.json(http.MethodPost, "/api/admin/modules/plan", map[string]string{"repo": notesRepo, "ref": ref}, http.StatusOK, &plan)
	require.True(t, plan.Allowed)
	require.Empty(t, plan.Problems)
	require.Equal(t, commit, plan.Commit)
	require.Equal(t, ref, plan.Tag)
	var job deployapi.Job
	b.json(http.MethodPost, "/api/admin/modules/notes/deploy",
		map[string]any{"repo": notesRepo, "commit": plan.Commit, "tag": plan.Tag}, http.StatusOK, &job)
	job = finishJob(t, b, job.ID)
	require.Equal(t, deployapi.JobSucceeded, job.State, "%+v\n%s", job.Steps, job.LogTail)
}

// finishJob polls job id until it ends; a finished job also queues the hub's sync.
func finishJob(t *testing.T, b *browser, id string) deployapi.Job {
	t.Helper()
	var job deployapi.Job
	eventually(t, time.Minute, 100*time.Millisecond, "job "+id, func() (bool, string) {
		b.json(http.MethodGet, "/api/admin/jobs/"+id, nil, http.StatusOK, &job)
		return job.State == deployapi.JobSucceeded || job.State == deployapi.JobFailed, job.State
	})
	return job
}

// waitModule waits until the hub's registry has notes at commit with tag.
func waitModule(t *testing.T, b *browser, commit, tag string) {
	t.Helper()
	eventually(t, time.Minute, 100*time.Millisecond, "the registry", func() (bool, string) {
		var mods []struct {
			ID     string `json:"id"`
			Commit string `json:"commit"`
			Tag    string `json:"tag"`
		}
		b.json(http.MethodGet, "/api/admin/modules", nil, http.StatusOK, &mods)
		for _, m := range mods {
			if m.ID == "notes" {
				return m.Commit == commit && m.Tag == tag, m.Commit + " " + m.Tag
			}
		}
		return false, "no notes yet"
	})
}

func releaseOf(t *testing.T, b *browser, query string) deployapi.Release {
	t.Helper()
	var rel deployapi.Release
	b.json(http.MethodGet, "/api/admin/modules/notes/release"+query, nil, http.StatusOK, &rel)
	return rel
}

// eventually polls check every interval until it reports done, or fails the test after timeout with its last note.
func eventually(t *testing.T, timeout, interval time.Duration, what string, check func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		done, note := check()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: gave up after %s: %s", what, timeout, note)
		}
		select {
		case <-t.Context().Done():
			t.Fatalf("%s: %v", what, t.Context().Err())
		case <-time.After(interval):
		}
	}
}
