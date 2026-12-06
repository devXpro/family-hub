package jobs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
)

var allSucceeded = []string{"fetch=succeeded", "check=succeeded", "build=succeeded", "image=succeeded",
	"sandbox=succeeded", "swap=succeeded"}

func TestDeployRollbackForward(t *testing.T) {
	h := newHarness(t)
	h.fetch.secrets = []string{"API_KEY"}
	r := h.open()

	j := h.deploy(c1, map[string]string{"API_KEY": "s3cr3t-value"})
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, allSucceeded, steps(j))
	assert.Equal(t, deployapi.JobDeploy, j.Kind)
	assert.False(t, j.FinishedAt.IsZero())
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c1, info.Commit)
	assert.Empty(t, info.PrevCommit)
	assert.Equal(t, string(core.ModuleRunning), info.State)
	assert.Equal(t, "http://fh-mod-hello:8080", info.Upstream)
	assert.Equal(t, "github.com/example/hello", info.Repo)
	assert.Equal(t, "hello", info.Manifest.ID)
	assert.Equal(t, c1, h.rt.Running("hello"))
	assert.Equal(t, "s3cr3t-value", h.rt.secrets["hello"]["API_KEY"])
	assert.Equal(t, []string{"reconcile []", "sandbox hello 1111", "secrets hello API_KEY", "swap hello ->1111"}, h.rt.Calls())

	j = h.deploy(c2, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit)
	assert.Equal(t, c1, info.PrevCommit)
	assert.Equal(t, c2, h.rt.Running("hello"))
	assert.Contains(t, h.rt.Calls(), "swap hello 1111>2222")
	assert.Equal(t, []string{build.Tag("hello", c2), build.Tag("hello", c1)}, h.builder.pruned[len(h.builder.pruned)-1])

	j = h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, []string{"image=succeeded", "swap=succeeded"}, steps(j))
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c1, info.Commit)
	assert.Equal(t, c2, info.PrevCommit)
	assert.Equal(t, c1, h.rt.Running("hello"))

	j = h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit, "a second rollback goes forward again")
	assert.Equal(t, c1, info.PrevCommit)

	assert.Len(t, r.Modules(), 1)
	got, err := r.Job(j.ID)
	require.NoError(t, err)
	assert.Equal(t, j.ID, got.ID)
}

func TestDeployRefusesBadRequests(t *testing.T) {
	good := deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c1}
	tests := []struct {
		name string
		id   string
		edit func(r *deployapi.DeployRequest)
		want error
	}{
		{"module id", "Hello", func(*deployapi.DeployRequest) {}, check.ErrInvalid},
		{"module id with a path", "../x", func(*deployapi.DeployRequest) {}, check.ErrInvalid},
		{"repo", "hello", func(r *deployapi.DeployRequest) { r.Repo = "file:///srv/x" }, check.ErrInvalid},
		{"short commit", "hello", func(r *deployapi.DeployRequest) { r.Commit = "main" }, check.ErrInvalid},
		{"upper-case commit", "hello", func(r *deployapi.DeployRequest) { r.Commit = strings.ToUpper("abcdef" + c1[6:]) }, check.ErrInvalid},
		{"path", "hello", func(r *deployapi.DeployRequest) { r.Path = "../x" }, check.ErrInvalid},
		{"a directory of the repo (the root only)", "hello", func(r *deployapi.DeployRequest) { r.Path = "app" },
			check.ErrInvalid},
		{"reserved secret", "hello", func(r *deployapi.DeployRequest) { r.Secrets = map[string]string{"HUB_KEK": "x"} }, check.ErrInvalid},
		{"lower-case secret", "hello", func(r *deployapi.DeployRequest) { r.Secrets = map[string]string{"key": "x"} }, check.ErrInvalid},
		{"huge secret", "hello", func(r *deployapi.DeployRequest) {
			r.Secrets = map[string]string{"KEY": strings.Repeat("x", maxSecretBytes+1)}
		}, check.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			r := h.open()
			req := good
			tt.edit(&req)
			_, err := r.Deploy(tt.id, req)
			require.ErrorIs(t, err, tt.want)
			assert.NotContains(t, err.Error(), strings.Repeat("x", 10), "errors never carry secret values")
			assert.Empty(t, h.fetch.fetched)
		})
	}

	h := newHarness(t)
	h.allow.ok = false
	_, err := h.open().Deploy("hello", good)
	require.ErrorIs(t, err, core.ErrForbidden)
}

func TestDeployFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(h *harness)
		secrets map[string]string
		failed  string // the step that fails
		inLog   string
	}{
		{"fetch", func(h *harness) { h.fetch.err = errors.New("git clone: repository not found") }, nil, "fetch", "repository not found"},
		{"manifest of another module", func(h *harness) { h.fetch.id = "school" }, nil, "check", "manifest.id"},
		{"contract problem", func(h *harness) {
			h.fetch.files = map[string]string{"Dockerfile": "FROM alpine\nUSER root\nEXPOSE 8080\n"}
		}, nil, "check", "dockerfile.user"},
		{"undeclared secret", func(*harness) {}, map[string]string{"API_KEY": "s3cr3t-value"}, "check", "secret.unknown"},
		{"build", func(h *harness) { h.builder.buildErr = errors.New("build: exit status 1") }, nil, "build", "exit status 1"},
		{"image", func(h *harness) {
			h.builder.problems = []deployapi.Problem{{Code: "image.user", Message: "root", Fatal: true}}
		}, nil, "image", "image.user"},
		{"sandbox", func(h *harness) { h.rt.sandboxErr = errors.New("conformance: 3 checks failed") }, nil, "sandbox", "3 checks failed"},
		{"first swap", func(h *harness) { h.rt.swapErr = errors.New("health check timed out") }, nil, "swap", "health check timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			tt.setup(h)
			r := h.open()
			j := h.deploy(c1, tt.secrets)
			require.Equal(t, deployapi.JobFailed, j.State)
			var after bool
			for _, s := range j.Steps {
				switch {
				case s.Name == tt.failed:
					assert.Equal(t, deployapi.JobFailed, s.State)
					assert.NotEmpty(t, s.Detail)
					after = true
				case after:
					assert.Equal(t, deployapi.JobQueued, s.State, "steps after the failure never run")
				default:
					assert.Equal(t, deployapi.JobSucceeded, s.State)
				}
			}
			assert.Contains(t, j.LogTail, tt.inLog)
			assert.NotContains(t, j.LogTail, "s3cr3t-value")
			_, err := r.Module("hello")
			require.ErrorIs(t, err, core.ErrNotFound, "a failed first deploy leaves no record")
			assert.Empty(t, h.rt.Running("hello"))
		})
	}
}

func TestSwapFailureOfARunningModule(t *testing.T) {
	for _, restores := range []bool{true, false} {
		t.Run(map[bool]string{true: "restored", false: "not restored"}[restores], func(t *testing.T) {
			h := newHarness(t)
			r := h.open()
			require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)

			h.rt.swapErr, h.rt.swapRestores = errors.New("health check timed out"), restores
			j := h.deploy(c2, nil)
			require.Equal(t, deployapi.JobFailed, j.State)
			info, err := r.Module("hello")
			require.NoError(t, err)
			assert.Equal(t, c1, info.Commit, "the record changes only on success")
			if restores {
				assert.Equal(t, string(core.ModuleRunning), info.State)
				assert.Contains(t, j.Steps[5].Detail, "previous version runs again")
				assert.Equal(t, c1, h.rt.Running("hello"))
			} else {
				assert.Equal(t, string(core.ModuleFailed), info.State)
			}
		})
	}
}

// A redeploy of the previous commit is built, checked and sandboxed under the job's own tag. When it fails
// the image checks or the sandbox, the commit's tag still names the image that passed them, which a rollback then
// runs without a rebuild; the failed build's tag is gone.
func TestFailedRedeployKeepsTheImageOfTheRollback(t *testing.T) {
	for name, fail := range map[string]func(h *harness){
		"image checks": func(h *harness) {
			h.builder.problems = []deployapi.Problem{{Code: "image.volume", Message: "VOLUME /x", Fatal: true}}
		},
		"sandbox": func(h *harness) { h.rt.sandboxErr = errors.New("conformance: 1 check failed") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			r := h.open()
			require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
			require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
			passed := h.builder.madeBy(build.Tag("hello", c1))
			require.Equal(t, 1, passed)

			fail(h)
			j := h.deploy(c1, nil)
			require.Equal(t, deployapi.JobFailed, j.State)
			assert.Equal(t, passed, h.builder.madeBy(build.Tag("hello", c1)), "the tag still names the image that passed")
			assert.Equal(t, []string{build.Tag("hello", c1), build.Tag("hello", c2)}, h.builder.tags())

			builds := len(h.builder.built)
			j = h.run(r.Rollback("hello"))
			require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
			assert.Len(t, h.builder.built, builds, "no rebuild")
			assert.Equal(t, c1, h.rt.Running("hello"))
		})
	}
}

// A deploy checks and sandboxes the job's build under the job's tag and only then gives it the commit's tag.
func TestDeployPromotesTheSandboxedBuild(t *testing.T) {
	h := newHarness(t)
	h.open()
	j := h.deploy(c1, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	stage := build.Request{Module: "hello", Commit: c1, Stage: j.ID}.Image()
	assert.Equal(t, []string{stage}, h.rt.sandboxed)
	assert.Equal(t, []string{stage}, h.builder.checked)
	assert.Equal(t, 1, h.builder.madeBy(build.Tag("hello", c1)))
	assert.Equal(t, []string{build.Tag("hello", c1)}, h.builder.tags(), "the stage tag is gone")
}

func TestOneJobPerModule(t *testing.T) {
	h := newHarness(t)
	h.fetch.secrets = []string{"API_KEY"}
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)

	h.rt.swapEntered, h.rt.swapGate = make(chan struct{}, 1), make(chan struct{})
	j, err := r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c2})
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobRunning, j.State)
	<-h.rt.swapEntered

	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleDeploying), info.State)
	live, err := r.Job(j.ID)
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobRunning, live.State)

	_, err = r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c3})
	require.ErrorIs(t, err, core.ErrConflict)
	_, err = r.Stop("hello")
	require.ErrorIs(t, err, core.ErrConflict)
	require.ErrorIs(t, r.SetSecrets(t.Context(), "hello", map[string]string{"API_KEY": "v"}), core.ErrConflict)

	close(h.rt.swapGate)
	done := h.run(j, nil)
	assert.Equal(t, deployapi.JobSucceeded, done.State)
	require.NoError(t, r.SetSecrets(t.Context(), "hello", map[string]string{"API_KEY": "v"}))
}

func TestStartStopRemove(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	for _, f := range []func(string) (deployapi.Job, error){r.Start, r.Stop, r.Rollback} {
		_, err := f("hello")
		require.ErrorIs(t, err, core.ErrNotFound)
	}
	_, err := r.Remove("hello", false)
	require.ErrorIs(t, err, core.ErrNotFound)

	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	_, err = r.Rollback("hello")
	require.ErrorIs(t, err, core.ErrConflict, "nothing to roll back to")

	j := h.run(r.Stop("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	info, _ := r.Module("hello")
	assert.Equal(t, string(core.ModuleStopped), info.State)
	assert.Empty(t, h.rt.Running("hello"))
	rec, err := r.record("hello")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleStopped, rec.Desired)

	j = h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, []string{"image=succeeded", "start=succeeded"}, steps(j))
	info, _ = r.Module("hello")
	assert.Equal(t, string(core.ModuleRunning), info.State)
	assert.Equal(t, c1, h.rt.Running("hello"))

	h.rt.startErr = errors.New("health check timed out")
	j = h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	info, _ = r.Module("hello")
	assert.Equal(t, string(core.ModuleFailed), info.State)
	h.rt.startErr = nil

	j = h.run(r.Remove("hello", false))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	_, err = r.Module("hello")
	require.ErrorIs(t, err, core.ErrNotFound)
	assert.Contains(t, h.rt.Calls(), "remove hello wipe=false")
	assert.Empty(t, h.builder.pruned[len(h.builder.pruned)-1], "every image of the module goes")

	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Remove("hello", true)).State)
	assert.Contains(t, h.rt.Calls(), "remove hello wipe=true")
}

func TestSetSecrets(t *testing.T) {
	h := newHarness(t)
	h.fetch.secrets = []string{"API_KEY"}
	r := h.open()
	require.ErrorIs(t, r.SetSecrets(t.Context(), "hello", map[string]string{"API_KEY": "v"}), core.ErrNotFound)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)

	err := r.SetSecrets(t.Context(), "hello", map[string]string{"OTHER": "s3cr3t-value"})
	require.ErrorIs(t, err, check.ErrInvalid)
	assert.NotContains(t, err.Error(), "s3cr3t-value")
	require.ErrorIs(t, r.SetSecrets(t.Context(), "hello", map[string]string{"HUB_DB_URL": "x"}), check.ErrInvalid)
	require.ErrorIs(t, r.SetSecrets(t.Context(), "../x", map[string]string{"API_KEY": "x"}), check.ErrInvalid)

	require.NoError(t, r.SetSecrets(t.Context(), "hello", map[string]string{"API_KEY": "new-value"}))
	assert.Equal(t, "new-value", h.rt.secrets["hello"]["API_KEY"])
}

func TestRuntimeOutputIsRedacted(t *testing.T) {
	h := newHarness(t)
	h.fetch.secrets = []string{"API_KEY"}
	h.rt.sandboxLog = "conformance: the module echoed s3cr3t-value back\n"
	h.open()
	j := h.deploy(c1, map[string]string{"API_KEY": "s3cr3t-value"})
	require.Equal(t, deployapi.JobSucceeded, j.State)
	assert.Contains(t, j.LogTail, "echoed [redacted] back")
	assert.NotContains(t, j.LogTail, "s3cr3t-value")
	data, err := os.ReadFile(filepath.Join(h.config().JobsDir, j.ID+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "s3cr3t-value")
}

func TestReconcileIsRetried(t *testing.T) {
	h := newHarness(t)
	h.rt.reconcileErr = []error{errors.New("the firewall helper failed")}
	h.open()
	j := h.deploy(c1, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, []string{"reconcile []", "reconcile []"}, h.rt.Calls()[:2])
	require.Eventually(t, func() bool { return h.logs.FilterLevelExact(zapcore.ErrorLevel).Len() == 1 }, time.Second, time.Millisecond)
	assert.Contains(t, h.logs.FilterLevelExact(zapcore.ErrorLevel).All()[0].ContextMap()["error"], "firewall helper failed")
}

func TestReconcileFailureFailsTheStep(t *testing.T) {
	h := newHarness(t)
	h.rt.reconcileErr = []error{errors.New("boom"), errors.New("boom again")}
	h.open()
	j := h.deploy(c1, nil)
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Equal(t, deployapi.JobFailed, j.Steps[2].State, "the deploy reconciles before the build (the builder's network)")
	assert.Contains(t, j.Steps[2].Detail, "the runtime is not ready")
	assert.Empty(t, h.builder.built, "nothing is built before the runtime reconciled")
	assert.NotContains(t, h.rt.Calls(), "sandbox hello 1111", "nothing runs before the runtime reconciled")
}

func TestRestartRestoresModules(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	first := h.deploy(c1, nil)
	require.Equal(t, deployapi.JobSucceeded, first.State)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	require.NoError(t, r.Close(t.Context()))
	assert.Equal(t, "stop hello", h.rt.Calls()[len(h.rt.Calls())-1])
	assert.Empty(t, h.rt.Running("hello"))

	// A new server: the same folder, an empty image store, a fresh runtime.
	h.rt, h.builder = newFakeRuntime(), &fakeBuilder{}
	h.fetch.fetched = nil
	r2 := h.open()
	j := h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Contains(t, j.Steps[0].Detail, "rebuilt")
	assert.Contains(t, j.Steps[0].Detail, "conformance passed")
	assert.Equal(t, []string{c2}, h.fetch.fetched, "the missing image is rebuilt from the recorded commit")
	assert.Equal(t, []string{"reconcile [hello]", "sandbox hello 2222", "start hello 2222"}, h.rt.Calls(),
		"a rebuilt image passes the sandbox before it starts")
	info, err := r2.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleRunning), info.State)
	assert.Equal(t, c1, info.PrevCommit)

	old, err := r2.Job(first.ID)
	require.NoError(t, err, "finished jobs are read from disk")
	assert.Equal(t, deployapi.JobSucceeded, old.State)
}

func TestStoppedModulesStayStopped(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	require.NoError(t, r.Close(t.Context()))

	h.rt = newFakeRuntime()
	r2 := h.open()
	require.Eventually(t, func() bool { return len(h.rt.Calls()) > 0 }, time.Second, time.Millisecond)
	assert.Equal(t, []string{"reconcile [hello]"}, h.rt.Calls())
	info, err := r2.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleStopped), info.State)
}

func TestCloseInterruptsJobs(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	h.rt.swapEntered, h.rt.swapGate = make(chan struct{}, 1), make(chan struct{})
	j, err := r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c2})
	require.NoError(t, err)
	<-h.rt.swapEntered

	require.NoError(t, r.Close(t.Context()))
	got := h.run(j, nil)
	assert.Equal(t, deployapi.JobFailed, got.State)
	assert.Contains(t, got.Steps[5].Detail, "interrupted")
	assert.Contains(t, h.rt.Calls(), "stop hello")
	_, err = r.Start("hello")
	require.ErrorIs(t, err, core.ErrConflict, "no new jobs while stopping")
	rec, err := r.record("hello")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleRunning, rec.Desired, "the next start restores it")
}

func TestRecoverInterruptedJobs(t *testing.T) {
	h := newHarness(t)
	cfg := h.config()
	require.NoError(t, os.MkdirAll(cfg.JobsDir, 0o700))
	write := func(j deployapi.Job) string {
		data, err := json.Marshal(j)
		require.NoError(t, err)
		p := filepath.Join(cfg.JobsDir, j.ID+".json")
		require.NoError(t, os.WriteFile(p, data, 0o600))
		return p
	}
	cut := deployapi.Job{ID: "job_aaaaaaaaaaaaaaaa", Module: "hello", Kind: deployapi.JobDeploy, State: deployapi.JobRunning,
		Steps: []deployapi.Step{{Name: "fetch", State: deployapi.JobSucceeded}, {Name: "build", State: deployapi.JobRunning}}}
	write(cut)
	old := write(deployapi.Job{ID: "job_bbbbbbbbbbbbbbbb", State: deployapi.JobSucceeded})
	past := time.Now().Add(-31 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(old, past, past))
	require.NoError(t, os.MkdirAll(filepath.Join(cfg.WorkDir, "job-123", "src"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.WorkDir, "keep.txt"), []byte("not ours"), 0o600))

	r := h.open()
	got, err := r.Job(cut.ID)
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobFailed, got.State)
	assert.Equal(t, "interrupted: the deployer restarted", got.Steps[1].Detail)
	_, err = r.Job("job_bbbbbbbbbbbbbbbb")
	require.ErrorIs(t, err, core.ErrNotFound, "job records expire")
	_, err = os.Stat(filepath.Join(cfg.WorkDir, "job-123"))
	assert.True(t, os.IsNotExist(err), "checkouts of a crashed run are removed")
	_, err = os.Stat(filepath.Join(cfg.WorkDir, "keep.txt"))
	assert.NoError(t, err, "only the deployer's own directories are removed")

	for _, id := range []string{"nope", "job_AAAAAAAAAAAAAAAA", "../state", "job_cccccccccccccccc"} {
		_, err := r.Job(id)
		require.ErrorIs(t, err, core.ErrNotFound, id)
	}
}

func TestOpenRefusesADamagedState(t *testing.T) {
	h := newHarness(t)
	cfg := h.config()
	require.NoError(t, os.MkdirAll(filepath.Dir(cfg.StateFile), 0o700))
	require.NoError(t, os.WriteFile(cfg.StateFile, []byte("{not json"), 0o600))
	r := New(cfg, Deps{Runtime: h.rt})
	require.Error(t, r.Open(t.Context()))
}

func TestPlanAndAllowlistPassThrough(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	resp, err := r.Plan(t.Context(), deployapi.PlanRequest{})
	require.NoError(t, err)
	assert.Equal(t, c1, resp.Commit)
	patterns, err := r.Allowlist()
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/example/*"}, patterns)
}

func TestStateFileIsPrivate(t *testing.T) {
	h := newHarness(t)
	h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	info, err := os.Stat(h.config().StateFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
