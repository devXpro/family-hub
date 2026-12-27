package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/devXpro/mcp-gatekeeper/adminsock"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// `hub admin module install` waits for a module's job: a first build can take many minutes on a small server.
const (
	installTimeout = 30 * time.Minute // --timeout's default, as long as the hub watches a job (modules.Options)
	installPoll    = 2 * time.Second  // how often the job is asked for
	installBeat    = time.Minute      // a step that runs this long is reported again
	registryWait   = 30 * time.Second // after the job, how long the registry may take to show the module
	logLines       = 20               // the lines of the job's log shown when it fails
)

// stepWords says what each step of a deploy job does, as Admin → Install a module shows it.
var stepWords = map[string]string{
	"resolve": "Finding the commit", "fetch": "Fetching the code", "check": "Checking the module",
	"build": "Building the image", "image": "Checking the image", "sandbox": "Testing in a sandbox",
	"swap": "Starting the new version", "health": "Waiting for the module to answer", "start": "Starting",
}

func words(step string) string {
	if w, ok := stepWords[step]; ok {
		return w
	}
	return step
}

// installing remembers the deploy jobs `module install` started, by module, so a second install of a module whose
// job still runs waits for that job instead of failing on the deployer's "busy". The operator's Ctrl-C ends the CLI
// but not the job: `docker compose exec` leaves the command running in the hub, and the deployer goes on anyway.
type installing struct {
	mu   sync.Mutex
	jobs map[core.ModuleID]string
}

func (in *installing) get(id core.ModuleID) string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.jobs[id]
}

func (in *installing) set(id core.ModuleID, job string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.jobs == nil {
		in.jobs = map[core.ModuleID]string{}
	}
	if job == "" {
		delete(in.jobs, id)
		return
	}
	in.jobs[id] = job
}

// source is what `module install` installs: a repo and one ref of it.
type source struct{ repo, ref string }

func (s source) String() string { return s.repo + "@" + s.ref }

// parseSource reads <repo>@<ref>. The repo is host/owner/name, owner/name (GitHub's) or a link to it; the deployer
// checks it again, strictly.
func parseSource(arg string) (source, error) {
	repo, ref, ok := strings.Cut(strings.TrimSpace(arg), "@")
	if !ok || ref == "" {
		return source{}, fmt.Errorf("%w: give the module as <repo>@<ref>, e.g. github.com/example/notes@main",
			adminsock.ErrUsage)
	}
	if strings.ContainsAny(ref, ", ") {
		return source{}, fmt.Errorf("%w: give one ref: a branch, a tag or a commit, not %q", adminsock.ErrUsage, ref)
	}
	repo = strings.TrimPrefix(repo, "https://")
	repo = strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git")
	if strings.Count(repo, "/") == 1 {
		repo = "github.com/" + repo
	}
	return source{repo: repo, ref: ref}, nil
}

// parseOne parses flags before and after the one argument a command takes.
func parseOne(fs *flag.FlagSet, args []string) (string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return "", fmt.Errorf("%w: %w", adminsock.ErrUsage, err)
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != 1 {
		return "", fmt.Errorf("%w: give one module as <repo>@<ref>", adminsock.ErrUsage)
	}
	return pos[0], nil
}

// sameRepo compares two host/owner/name repos as GitHub does: without regard to case.
func sameRepo(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, ".git"), strings.TrimSuffix(b, ".git"))
}

// --- module install ---

// moduleInstall is `hub admin module install`: what Admin → Install a module does, from the server. It plans the
// source (the deployer fetches it and checks the manifest), shows what the manifest declares, refuses it when the
// allowlist does or a check is fatal, deploys the planned commit, reports the job's steps as they end and waits until
// the hub shows the module running. With --if-missing a repo the deployer has a module of is left as it is, whatever
// its commit, so the installer runs again without updating anything; only a repo without a module (never installed, or
// a first install that failed or was cut short, which leaves none) is installed. A module that is there but failed is
// an error either way: installing it again would not start it. Everything it prints comes from a module's repo or its
// build in part, and goes to root's terminal: control characters are dropped (clean).
func (c *cmds) moduleInstall(ctx context.Context, inv adminsock.Invocation) error {
	inv.Out = cleanWriter{inv.Out}
	if err := c.install(ctx, inv); err != nil {
		return cleanError{err}
	}
	return nil
}

func (c *cmds) install(ctx context.Context, inv adminsock.Invocation) error {
	var ifMissing bool
	fs := flag.NewFlagSet("module install", flag.ContinueOnError)
	fs.BoolVar(&ifMissing, "if-missing", false, "")
	timeout := fs.Duration("timeout", installTimeout, "")
	arg, err := parseOne(fs, inv.Args)
	if err != nil {
		return err
	}
	if *timeout <= 0 {
		return fmt.Errorf("%w: --timeout must be positive, e.g. 30m", adminsock.ErrUsage)
	}
	src, err := parseSource(arg)
	if err != nil {
		return err
	}
	out := inv.Out
	if ifMissing {
		infos, err := c.dep.Modules(ctx)
		if err != nil {
			return fmt.Errorf("cannot ask the deployer which modules run: %w", err)
		}
		for _, info := range infos {
			if sameRepo(info.Repo, src.repo) {
				return installedAlready(out, info, "is installed already")
			}
		}
	}

	_, _ = fmt.Fprintf(out, "Checking %s: the deployer fetches it and reads its manifest...\n", src)
	plan, err := c.mods.Plan(ctx, deployapi.PlanRequest{Repo: src.repo, Ref: src.ref})
	if errors.Is(err, modules.ErrInvalid) {
		return fmt.Errorf("%w: %w", adminsock.ErrUsage, err)
	}
	if err != nil {
		return fmt.Errorf("cannot check %s: %w", src, err)
	}
	m := plan.Manifest
	id, name := core.ModuleID(m.ID), moduleName(m.Name, m.ID)
	if !plan.Allowed {
		return fmt.Errorf("%s is not on the allowlist, so the deployer may not build it. Allow it first (docs/INSTALL.md, "+
			"\"Which repos\"): docker compose exec deployer deployer allow add '%s'", src.repo, src)
	}
	var fatal []string
	for _, p := range plan.Problems {
		kind := "warning"
		if p.Fatal {
			kind, fatal = "refused", append(fatal, p.Message)
		}
		_, _ = fmt.Fprintf(out, "  %s: %s\n", kind, p.Message)
	}
	if len(fatal) > 0 {
		return fmt.Errorf("%s cannot be installed: %s", src, strings.Join(fatal, "; "))
	}
	version := ""
	if m.Version != "" {
		version = " " + m.Version
	}
	tag := ""
	if plan.Tag != "" {
		tag = ", tag " + plan.Tag
	}
	_, _ = fmt.Fprintf(out, "%s%s (%s), commit %s%s\n", name, version, id, short(plan.Commit), tag)
	_, _ = fmt.Fprintf(out, "  It declares: %s\n", declares(m))

	running, err := c.dep.Module(ctx, id)
	fresh := errors.Is(err, core.ErrNotFound) // no module of that id: none of its secrets is set
	switch {
	case err == nil && running.Commit == plan.Commit:
		return installedAlready(out, running, "is installed at this commit already")
	case err == nil:
		_, _ = fmt.Fprintf(out, "%s runs commit %s: this installs commit %s over it.\n", name, short(running.Commit),
			short(plan.Commit))
	case !fresh:
		return fmt.Errorf("cannot ask the deployer about %s: %w", id, err)
	}

	job, err := c.ownJob(ctx, id)
	if err != nil {
		return err
	}
	if job.ID != "" {
		_, _ = fmt.Fprintf(out, "An install of %s started earlier runs still (job %s): waiting for it.\n", name, job.ID)
	} else {
		job, err = c.mods.Deploy(ctx, id, deployapi.DeployRequest{Repo: src.repo, Commit: plan.Commit, Tag: plan.Tag},
			"", "")
		if err != nil {
			return fmt.Errorf("cannot start the install of %s: %w", name, err)
		}
		c.installs.set(id, job.ID)
		_, _ = fmt.Fprintf(out, "Installing %s (job %s); the first build of a module takes a few minutes.\n", name, job.ID)
	}
	start := time.Now()
	job, err = c.waitJob(ctx, out, job, *timeout)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	c.installs.set(id, "")
	if job.State != deployapi.JobSucceeded {
		showLog(out, job.LogTail)
		return fmt.Errorf("%s was not installed: %s", name, failure(job))
	}
	took := time.Since(start).Round(time.Second)
	if state := c.waitRegistry(ctx, id); state != core.ModuleRunning {
		return fmt.Errorf("%s was built (%s), but the hub does not show it running after %s (its state: %s): look in "+
			"Admin → %s, or read its log: docker logs fh-mod-%s", name, took, c.registryWait(),
			cmpOr(string(state), "unknown"), name, id)
	}
	if fresh && len(m.Secrets) > 0 {
		_, _ = fmt.Fprintf(out, "%s is built and started (%s), and waits for its secrets (%s): it works once they are "+
			"set in Admin → %s → Secrets.\n", name, took, strings.Join(m.Secrets, ", "), name)
		return nil
	}
	_, _ = fmt.Fprintf(out, "%s is installed and running (%s).\n", name, took)
	return nil
}

// declares says in one line what a manifest declares it may do, as Admin → Install a module shows it: the hosts it
// reaches (egress, which the hub does not enforce), the notifications it sends and the secrets it needs.
func declares(m contract.Manifest) string {
	list := func(what string, items []string, none string) string {
		if len(items) == 0 {
			return none
		}
		return what + strings.Join(items, ", ")
	}
	return list("egress: ", m.Egress, "egress: none declared") + "; " +
		list("notifications: ", m.Notify, "no notifications") + "; " + list("secrets: ", m.Secrets, "no secrets")
}

// clean drops the control characters of s but newline and tab: a manifest's name, a step's detail or a build log
// must not drive root's terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, s)
}

// cleanWriter writes through clean.
type cleanWriter struct{ w io.Writer }

func (c cleanWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(c.w, clean(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// cleanError is an error whose message is cleaned; errors.Is still sees what it wraps (the admin socket's codes).
type cleanError struct{ err error }

func (e cleanError) Error() string { return clean(e.err.Error()) }
func (e cleanError) Unwrap() error { return e.err }

func moduleName(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// installedAlready ends an install whose module is there: nothing to do, unless the module failed (it does not run,
// and installing it again would not start it), which is an error that says where to look.
func installedAlready(out io.Writer, info deployapi.ModuleInfo, what string) error {
	name := moduleName(info.Manifest.Name, info.ID)
	if core.ModuleState(info.State) == core.ModuleFailed {
		return fmt.Errorf("%s is installed (commit %s) but does not run: its state is failed. Start it in Admin → %s, "+
			"or read its log: docker logs fh-mod-%s", name, short(info.Commit), name, info.ID)
	}
	_, _ = fmt.Fprintf(out, "%s %s (%s, commit %s): nothing to do.\n", name, what, info.State, short(info.Commit))
	return nil
}

// ownJob returns the deploy job of module id that an earlier `module install` started and that runs still; the zero
// Job when there is none.
func (c *cmds) ownJob(ctx context.Context, id core.ModuleID) (deployapi.Job, error) {
	jobID := c.installs.get(id)
	if jobID == "" {
		return deployapi.Job{}, nil
	}
	j, err := c.mods.Job(ctx, jobID)
	if errors.Is(err, core.ErrNotFound) || err == nil && finished(j) {
		c.installs.set(id, "")
		return deployapi.Job{}, nil
	}
	if err != nil {
		return deployapi.Job{}, fmt.Errorf("cannot ask the deployer for job %s: %w", jobID, err)
	}
	return j, nil
}

func finished(j deployapi.Job) bool {
	return j.State == deployapi.JobSucceeded || j.State == deployapi.JobFailed
}

// stepSeen is what waitJob has told about a step.
type stepSeen struct {
	state      string
	since, saw time.Time
}

// waitJob follows job j until it ends, printing each step as it ends (and once a minute while one runs). It gives up
// after timeout, or when the deployer no longer knows the job; the job itself goes on.
func (c *cmds) waitJob(ctx context.Context, out io.Writer, j deployapi.Job, timeout time.Duration) (deployapi.Job, error) {
	every := c.pollEvery
	if every <= 0 {
		every = installPoll
	}
	deadline := time.Now().Add(timeout)
	seen := map[string]*stepSeen{}
	misses := 0
	for {
		report(out, j, seen)
		if finished(j) {
			return j, nil
		}
		if time.Now().After(deadline) {
			return j, fmt.Errorf("still installing after %s; the deployer goes on with it: follow it in Admin → "+
				"Modules, or run this again to wait for it", timeout)
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(every):
		}
		next, err := c.mods.Job(ctx, j.ID)
		switch {
		case errors.Is(err, core.ErrNotFound):
			return j, fmt.Errorf("the deployer no longer knows job %s (did it restart?): run this again", j.ID)
		case err != nil:
			if misses++; misses >= 30 {
				return j, fmt.Errorf("cannot ask the deployer for job %s: %w", j.ID, err)
			}
		default:
			misses, j = 0, next
		}
	}
}

// report prints the steps of j that ended since the last call, and a line for a step that has been running for
// another installBeat.
func report(out io.Writer, j deployapi.Job, seen map[string]*stepSeen) {
	now := time.Now()
	for _, s := range j.Steps {
		st := seen[s.Name]
		if st == nil {
			st = &stepSeen{since: now, saw: now}
			seen[s.Name] = st
		}
		if st.state == s.State {
			if s.State == deployapi.JobRunning && now.Sub(st.saw) >= installBeat {
				st.saw = now
				_, _ = fmt.Fprintf(out, "  %s: still running (%s)\n", words(s.Name), now.Sub(st.since).Round(time.Second))
			}
			continue
		}
		prev := st.state
		st.state, st.saw = s.State, now
		switch s.State {
		case deployapi.JobRunning:
			st.since = now
		case deployapi.JobSucceeded, "done", "ok":
			took := ""
			if prev == deployapi.JobRunning {
				if d := now.Sub(st.since).Round(time.Second); d >= time.Second {
					took = " (" + d.String() + ")"
				}
			}
			_, _ = fmt.Fprintf(out, "  %s: done%s\n", words(s.Name), took)
		case "skipped":
			_, _ = fmt.Fprintf(out, "  %s: skipped\n", words(s.Name))
		case deployapi.JobFailed:
			_, _ = fmt.Fprintf(out, "  %s: failed: %s\n", words(s.Name), cmpOr(s.Detail, "no detail"))
		}
	}
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// failure says where a failed job failed: its failed step with the deployer's detail, else its log's last line.
func failure(j deployapi.Job) string {
	for _, s := range j.Steps {
		if s.State == deployapi.JobFailed {
			return fmt.Sprintf("%s failed: %s", strings.ToLower(words(s.Name)), cmpOr(s.Detail, "no detail"))
		}
	}
	lines := strings.Split(strings.TrimSpace(j.LogTail), "\n")
	return "the job failed: " + cmpOr(strings.TrimSpace(lines[len(lines)-1]), "no detail")
}

// showLog prints the last lines of a failed job's log (build and check output, secret values redacted).
func showLog(out io.Writer, tail string) {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return
	}
	lines := strings.Split(tail, "\n")
	if len(lines) > logLines {
		lines = lines[len(lines)-logLines:]
	}
	_, _ = fmt.Fprintln(out, "  The end of the job's log:")
	for _, l := range lines {
		_, _ = fmt.Fprintf(out, "    | %s\n", l)
	}
}

// waitRegistry waits, for at most registryWait, until the hub's registry shows module id running, so the hub serves
// it as soon as the command ends. A finished job queues the sync already; this only waits for it. It returns the
// last state the registry showed, "" when it showed none.
func (c *cmds) waitRegistry(ctx context.Context, id core.ModuleID) core.ModuleState {
	every := c.pollEvery
	if every <= 0 {
		every = time.Second
	}
	deadline := time.Now().Add(c.registryWait())
	var state core.ModuleState
	for {
		if m, _, err := c.reg.Get(ctx, id); err == nil {
			state = m.State
			if state == core.ModuleRunning {
				return state
			}
		}
		if time.Now().After(deadline) {
			return state
		}
		select {
		case <-ctx.Done():
			return state
		case <-time.After(every):
		}
	}
}

// registryWait is how long waitRegistry waits; tests make it short.
func (c *cmds) registryWait() time.Duration {
	if c.regWait > 0 {
		return c.regWait
	}
	return registryWait
}
