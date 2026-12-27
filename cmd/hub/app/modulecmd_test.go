package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/adminsock"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	notesCommit = "0123456789abcdef0123456789abcdef01234567"
	olderCommit = "fedcba9876543210fedcba9876543210fedcba98"
)

// notesPlan is the deployer's plan of github.com/example/notes@main.
func notesPlan() deployapi.PlanResponse {
	return deployapi.PlanResponse{Allowed: true, Commit: notesCommit,
		Manifest: contract.Manifest{ID: "notes", Name: "Notes", Version: "1.2.0"}}
}

// steps is a deploy job's steps, each in its state.
func steps(states ...string) []deployapi.Step {
	names := []string{"fetch", "check", "build", "image", "sandbox", "swap"}
	out := make([]deployapi.Step, len(names))
	for i, n := range names {
		out[i] = deployapi.Step{Name: n, State: deployapi.JobQueued}
		if i < len(states) {
			out[i].State = states[i]
		}
	}
	return out
}

// running is the registry once notes runs.
func running() fakeRegistry {
	return fakeRegistry{mods: []core.Module{{ID: "notes", State: core.ModuleRunning, Commit: notesCommit}}}
}

// withoutSyncs drops the registry's own syncs (Modules), which a started job queues in the background.
func withoutSyncs(calls []string) []string {
	var out []string
	for _, c := range calls {
		if c != "Modules" {
			out = append(out, c)
		}
	}
	return out
}

const stOK, stRun, stFailed = deployapi.JobSucceeded, deployapi.JobRunning, deployapi.JobFailed

func TestModuleInstall(t *testing.T) {
	h := newHarness(t, running())
	plan := notesPlan()
	plan.Manifest.Egress = []string{"api.example.com", "*.example.org"}
	plan.Manifest.Notify = []string{"alert"}
	plan.Problems = []deployapi.Problem{{Code: "egress", Message: "it reaches example.com"}}
	h.dep.PlanAnswer = plan
	h.dep.setScript(
		deployapi.Job{State: stRun, Steps: steps(stRun)},
		deployapi.Job{State: stRun, Steps: steps(stOK, stOK, stRun)},
		deployapi.Job{State: stRun, Steps: steps(stOK, stOK, stRun)},
		deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)},
	)
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.NoError(t, err, out)
	assert.Equal(t, []string{"Plan github.com/example/notes@main:", "Module",
		"Deploy notes github.com/example/notes@" + notesCommit}, withoutSyncs(h.dep.Calls()))

	for _, want := range []string{
		"Checking github.com/example/notes@main: the deployer fetches it and reads its manifest...\n",
		"  warning: it reaches example.com\n",
		"Notes 1.2.0 (notes), commit 0123456789ab\n" +
			"  It declares: egress: api.example.com, *.example.org; notifications: alert; no secrets\n",
		"Installing Notes (job job_1); the first build of a module takes a few minutes.\n",
		"  Fetching the code: done\n  Checking the module: done\n",
		"  Building the image: done\n  Checking the image: done\n  Testing in a sandbox: done\n" +
			"  Starting the new version: done\n",
		"Notes is installed and running (",
	} {
		assert.Contains(t, out, want)
	}
	assert.Equal(t, 1, strings.Count(out, "Fetching the code"), "a step is told once: %s", out)

	// What Admin → Install a module does: the deploy is audited like the web's, as a system entry.
	entries := h.st.AuditEntries()
	require.Len(t, entries, 1)
	assert.Equal(t, "module.deploy", entries[0].Action)
	assert.Equal(t, "notes", entries[0].Target)
	assert.Equal(t, notesCommit, entries[0].Detail["commit"])
	assert.Empty(t, entries[0].Actor)
}

// A module that declares secrets, installed for the first time, has none set yet: it is not "running" for the
// operator until they are. An update keeps the secrets it had.
func TestModuleInstallWaitsForSecrets(t *testing.T) {
	h := newHarness(t, running())
	plan := notesPlan()
	plan.Manifest.Secrets = []string{"NOTES_KEY", "NOTES_URL"}
	h.dep.PlanAnswer = plan
	h.dep.setScript(deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)})
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.NoError(t, err, out)
	assert.Contains(t, out, "  It declares: egress: none declared; no notifications; secrets: NOTES_KEY, NOTES_URL\n")
	assert.Contains(t, out, "Notes is built and started (")
	assert.Contains(t, out, "), and waits for its secrets (NOTES_KEY, NOTES_URL): it works once they are set in Admin "+
		"→ Notes → Secrets.\n")
	assert.NotContains(t, out, "running")

	h.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Repo: "github.com/example/notes", Commit: olderCommit,
		State: string(core.ModuleRunning), Manifest: plan.Manifest})
	h.dep.setScript(deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)})
	out, err = h.run(t, "module install", "github.com/example/notes@main")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Notes is installed and running (")
	assert.NotContains(t, out, "waits for its secrets")
}

// A job that succeeded while the hub never shows the module running is no success: the command says what the hub
// shows, and fails.
func TestModuleInstallNotRunning(t *testing.T) {
	for _, reg := range []fakeRegistry{
		{mods: []core.Module{{ID: "notes", State: core.ModuleDeploying, Commit: notesCommit}}},
		{}, // the registry has not synced the module at all
	} {
		h := newHarness(t, reg)
		h.c.regWait = 20 * time.Millisecond
		h.dep.PlanAnswer = notesPlan()
		h.dep.setScript(deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)})
		out, err := h.run(t, "module install", "github.com/example/notes@main")
		require.Error(t, err)
		state := "unknown"
		if len(reg.mods) > 0 {
			state = "deploying"
		}
		assert.Contains(t, err.Error(), "Notes was built (")
		assert.Contains(t, err.Error(), "), but the hub does not show it running after 20ms (its state: "+state+"): look in "+
			"Admin → Notes, or read its log: docker logs fh-mod-notes")
		assert.NotContains(t, out, "is installed and running")
	}
}

// What comes from a module's repo or build (its manifest's name, a check's message, a step's detail, the build log)
// reaches root's terminal without control characters; newline and tab stay, and so do the admin socket's error codes.
func TestModuleInstallCleansTheTerminal(t *testing.T) {
	h := newHarness(t, running())
	plan := notesPlan()
	plan.Manifest.Name = "No\x1b[2Jtes\a"
	plan.Manifest.Egress = []string{"api.example.com\x1b]0;owned\x07"}
	plan.Problems = []deployapi.Problem{{Code: "x", Message: "a\x1b[31mwarning\x7f"}}
	h.dep.PlanAnswer = plan
	failed := deployapi.Job{State: stFailed, Steps: steps(stOK, stOK, stFailed),
		LogTail: "step\t1\x1b[1A\x1b[2K\nbuild \u009b31mfailed\r\n"}
	failed.Steps[2].Detail = "exit\x1b[0m status 1"
	h.dep.setScript(failed)
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.Error(t, err)
	for _, s := range []string{out, err.Error()} {
		for _, bad := range []string{"\x1b", "\a", "\x7f", "\r", "\u009b"} {
			assert.NotContains(t, s, bad)
		}
	}
	assert.Contains(t, out, "No[2Jtes 1.2.0 (notes)")
	assert.Contains(t, out, "  warning: a[31mwarning\n")
	assert.Contains(t, out, "egress: api.example.com]0;owned;")
	assert.Contains(t, out, "    | step\t1[1A[2K\n    | build 31mfailed\n")
	assert.Equal(t, "No[2Jtes was not installed: building the image failed: exit[0m status 1", err.Error())

	_, err = h.run(t, "module install", "github.com/example/notes@\x1b")
	require.ErrorIs(t, err, adminsock.ErrUsage, "the code survives the cleaning")
}

// --if-missing leaves a repo that has a module as it is, whatever its commit: the installer's re-run updates nothing.
func TestModuleInstallIfMissing(t *testing.T) {
	h := newHarness(t, running())
	h.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Repo: "github.com/example/notes", Commit: olderCommit,
		State: string(core.ModuleRunning), Manifest: contract.Manifest{ID: "notes", Name: "Notes"}})
	h.dep.PlanAnswer = notesPlan()
	out, err := h.run(t, "module install", "--if-missing", "https://github.com/Example/Notes.git@main")
	require.NoError(t, err)
	assert.Equal(t, "Notes is installed already (running, commit fedcba987654): nothing to do.\n", out)
	assert.Equal(t, []string{"Modules"}, h.dep.Calls(), "no plan, no deploy")

	// Without the flag it is an update, as in the web.
	h.dep.setScript(deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)})
	out, err = h.run(t, "module install", "github.com/example/notes@main", "--timeout", "1m")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Notes runs commit fedcba987654: this installs commit 0123456789ab over it.\n")

	// The commit that runs already is not deployed again.
	h.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Repo: "github.com/example/notes", Commit: notesCommit,
		State: string(core.ModuleRunning), Manifest: contract.Manifest{ID: "notes", Name: "Notes"}})
	calls := len(h.dep.Calls())
	out, err = h.run(t, "module install", "example/notes@main")
	require.NoError(t, err)
	assert.Contains(t, out, "Notes is installed at this commit already (running, commit 0123456789ab): nothing to do.\n")
	assert.NotContains(t, strings.Join(h.dep.Calls()[calls:], "\n"), "Deploy")

	// A module that is there but failed does not run: an error that says where to look, with or without the flag.
	h.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Repo: "github.com/example/notes", Commit: notesCommit,
		State: string(core.ModuleFailed), Manifest: contract.Manifest{ID: "notes", Name: "Notes"}})
	for _, args := range [][]string{{"--if-missing", "github.com/example/notes@main"}, {"github.com/example/notes@main"}} {
		_, err = h.run(t, "module install", args...)
		require.Error(t, err, "%q", args)
		assert.Equal(t, "Notes is installed (commit 0123456789ab) but does not run: its state is failed. Start it in "+
			"Admin → Notes, or read its log: docker logs fh-mod-notes", err.Error())
	}

	// A stopped one is left as the superadmin left it.
	h.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Repo: "github.com/example/notes", Commit: notesCommit,
		State: string(core.ModuleStopped), Manifest: contract.Manifest{ID: "notes", Name: "Notes"}})
	out, err = h.run(t, "module install", "--if-missing", "github.com/example/notes@main")
	require.NoError(t, err)
	assert.Equal(t, "Notes is installed already (stopped, commit 0123456789ab): nothing to do.\n", out)
}

func TestModuleInstallRefusals(t *testing.T) {
	h := newHarness(t, running())

	plan := notesPlan()
	plan.Allowed = false
	h.dep.PlanAnswer = plan
	_, err := h.run(t, "module install", "github.com/example/notes@main")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "github.com/example/notes is not on the allowlist")
	assert.Contains(t, err.Error(), "docker compose exec deployer deployer allow add 'github.com/example/notes@main'")

	plan = notesPlan()
	plan.Problems = []deployapi.Problem{{Code: "manifest.id", Message: "the id is taken", Fatal: true},
		{Code: "x", Message: "a warning"}}
	h.dep.PlanAnswer = plan
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.Error(t, err)
	assert.Equal(t, "github.com/example/notes@main cannot be installed: the id is taken", err.Error())
	assert.Contains(t, out, "  refused: the id is taken\n  warning: a warning\n")

	// The deployer cannot resolve the ref.
	h.dep.SetErr("Plan", &deployerError{msg: `ref "nope" not found`, is: core.ErrNotFound})
	_, err = h.run(t, "module install", "github.com/example/notes@nope")
	require.ErrorIs(t, err, core.ErrNotFound)
	assert.Contains(t, err.Error(), `cannot check github.com/example/notes@nope: modules: plan: ref "nope" not found`)
	h.dep.SetErr("Plan", nil)

	for _, args := range [][]string{
		{}, {"github.com/example/notes"}, {"github.com/example/notes@"}, {"github.com/example/notes@main,stable"},
		{"a@main", "b@main"}, {"--timeout", "0s", "github.com/example/notes@main"}, {"--nope", "x@y"},
	} {
		_, err := h.run(t, "module install", args...)
		require.ErrorIs(t, err, adminsock.ErrUsage, "%q", args)
	}
	for _, c := range h.dep.Calls() {
		assert.False(t, strings.HasPrefix(c, "Deploy"), "nothing was deployed: %s", c)
	}
}

type deployerError struct {
	msg string
	is  error
}

func (e *deployerError) Error() string { return e.msg }
func (e *deployerError) Unwrap() error { return e.is }

// A failed build names the step and shows the end of the log; the error is what the installer reports.
func TestModuleInstallFails(t *testing.T) {
	h := newHarness(t, running())
	h.dep.PlanAnswer = notesPlan()
	failedJob := deployapi.Job{State: stFailed, Steps: steps(stOK, stOK, stFailed),
		LogTail: strings.Repeat("noise\n", 30) + "#9 ERROR: go build: exit status 1\nbuild failed: exit status 1\n"}
	failedJob.Steps[2].Detail = "the build failed: exit status 1"
	h.dep.setScript(deployapi.Job{State: stRun, Steps: steps(stRun)}, failedJob)
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.Error(t, err)
	assert.Equal(t, "Notes was not installed: building the image failed: the build failed: exit status 1", err.Error())
	assert.Contains(t, out, "  Building the image: failed: the build failed: exit status 1\n")
	assert.Contains(t, out, "  The end of the job's log:\n")
	assert.Contains(t, out, "    | #9 ERROR: go build: exit status 1\n    | build failed: exit status 1\n")
	assert.Equal(t, 20, strings.Count(out, "    | "), "the last 20 lines")
	assert.NotContains(t, out, "is installed and running")

	// A job that does not end in time goes on; the command says so.
	h.dep.setScript(deployapi.Job{State: stRun, Steps: steps(stRun)})
	_, err = h.run(t, "module install", "--timeout", "30ms", "github.com/example/notes@main")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Notes: still installing after 30ms; the deployer goes on with it")

	// The deployer forgot the job (it restarted).
	h.dep.setScript()
	h.dep.SetErr("Job", &deployerError{msg: "no such job", is: core.ErrNotFound})
	_, err = h.run(t, "module install", "github.com/example/notes@main")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the deployer no longer knows job")
}

// The operator's Ctrl-C ends the command, not the job; the next install of the module waits for that job instead of
// deploying again (the deployer would refuse: busy).
func TestModuleInstallWaitsForItsEarlierJob(t *testing.T) {
	h := newHarness(t, running())
	h.dep.PlanAnswer = notesPlan()
	h.dep.setScript(deployapi.Job{State: stRun, Steps: steps(stRun)})
	ctx, cancel := context.WithCancel(t.Context())
	cmd := commandNamed(t, h, "module install")
	go func() {
		for !strings.Contains(strings.Join(h.dep.Calls(), "\n"), "Deploy") {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	err := cmd.Run(ctx, adminsock.Invocation{Args: []string{"github.com/example/notes@main"}, Out: &strings.Builder{}})
	require.ErrorIs(t, err, context.Canceled)

	h.dep.setScript(deployapi.Job{State: stRun, Steps: steps(stOK, stRun)},
		deployapi.Job{State: stOK, Steps: steps(stOK, stOK, stOK, stOK, stOK, stOK)})
	out, err := h.run(t, "module install", "github.com/example/notes@main")
	require.NoError(t, err, out)
	assert.Contains(t, out, "An install of Notes started earlier runs still (job job_1): waiting for it.\n")
	assert.Equal(t, 1, strings.Count(strings.Join(h.dep.Calls(), "\n"), "Deploy"), "deployed once")
}

func TestParseSource(t *testing.T) {
	for in, want := range map[string]source{
		"github.com/example/notes@main":             {"github.com/example/notes", "main"},
		"example/notes@v1.2.0":                      {"github.com/example/notes", "v1.2.0"},
		"https://github.com/example/notes.git@main": {"github.com/example/notes", "main"},
		"https://example.org/team/notes/@release/2": {"example.org/team/notes", "release/2"},
		" github.com/example/notes@" + notesCommit:  {"github.com/example/notes", notesCommit},
	} {
		got, err := parseSource(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "notes", "github.com/example/notes", "github.com/example/notes@", "x@a,b", "x@a b"} {
		_, err := parseSource(in)
		require.ErrorIs(t, err, adminsock.ErrUsage, "%q", in)
	}
}
