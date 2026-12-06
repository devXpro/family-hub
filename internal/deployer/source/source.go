// Package source fetches a module's source with git.
//
// Only https is allowed, hooks are off, submodules and LFS are never fetched, no system or global git config is
// read, and a repo may take at most 200 MB and 20000 files on disk. The fetch is a partial clone without checkout,
// then a checkout of one exact commit; the .git directory is removed afterwards, so it never reaches a build context.
//
// Only what the allowlist grants is checked out: a branch or tag must be one of the repo's allowed refs, and a
// commit must be reachable from one of them. A release tag vX.Y.Z is a name for its commit: it needs no
// entry of its own, but its commit must be reachable from an allowed ref like any other. A commit is never fetched
// by its id, and git never fetches a missing object on its own before the checkout, so a commit that lives only in
// a fork, or on an unlisted branch, is refused.
//
// The GitHub token in data/deployer/github-token goes to git as an HTTP header for https://github.com/ only,
// through the environment, never on a command line; it never appears in logs or errors.
package source

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/deployer/allow"
)

// Defaults of a fetch.
const (
	DefaultMaxBytes = 200 << 20
	DefaultMaxFiles = 20000 // files, links and directories; a module repo has hundreds
	DefaultTimeout  = 5 * time.Minute
	// TokenFileName is the GitHub token's name inside data/deployer.
	TokenFileName = "github-token"
	maxTokenBytes = 4 << 10
	outputTail    = 4 << 10
	// noLazyFetch keeps git from fetching a missing object from the remote by itself (git 2.44 and later).
	noLazyFetch = "GIT_NO_LAZY_FETCH=1"
)

// Errors of a fetch; they are wrapped with details that never hold the token. A ref or commit that the allowlist
// does not grant is an ErrNoRef ("not an allowed ref", "not reachable from an allowed ref").
var (
	ErrBadRef   = errors.New("bad ref")
	ErrNoRef    = errors.New("ref not found")
	ErrTooLarge = errors.New("repo too large")
)

var reCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// IsCommit reports whether s is a full 40-character commit id in lower case.
func IsCommit(s string) bool { return reCommit.MatchString(s) }

// ValidRef checks that ref is a 40-character commit or a plain branch or tag name (allow.ValidRefName).
func ValidRef(ref string) error {
	if IsCommit(ref) {
		return nil
	}
	if allow.ValidRefName(ref) != nil {
		return fmt.Errorf("%w %q: want a branch, a tag or a 40-character commit", ErrBadRef, ref)
	}
	return nil
}

// Allowlist tells the refs a repo may deploy from; *allow.File is one.
type Allowlist interface {
	Refs(repo allow.Repo) ([]string, error)
}

// Config of the fetcher.
type Config struct {
	Git       string        // the git binary; "git" when empty
	TokenFile string        // data/deployer/github-token; it may be missing
	Timeout   time.Duration // of a whole fetch; DefaultTimeout when zero
}

// Fetcher runs git.
type Fetcher struct {
	git       string
	tokenFile string
	timeout   time.Duration
	allow     Allowlist
	maxBytes  int64
	maxFiles  int
	poll      time.Duration
	local     string // tests only (export_test.go): fixture repos under this directory, over file://
}

// Option changes a Fetcher. Only tests have options (export_test.go).
type Option func(*Fetcher)

// New returns a Fetcher that checks out only what a grants. A nil a grants nothing.
func New(cfg Config, a Allowlist, opts ...Option) *Fetcher {
	f := &Fetcher{
		git:       cfg.Git,
		tokenFile: cfg.TokenFile,
		timeout:   cfg.Timeout,
		allow:     a,
		maxBytes:  DefaultMaxBytes,
		maxFiles:  DefaultMaxFiles,
		poll:      250 * time.Millisecond,
	}
	if f.git == "" {
		f.git = "git"
	}
	if f.timeout <= 0 {
		f.timeout = DefaultTimeout
	}
	for _, o := range opts {
		o(f)
	}
	return f
}

// Module provides *Fetcher.
var Module = fx.Module("source", fx.Provide(func(cfg Config, a *allow.File) *Fetcher { return New(cfg, a) }))

// globalArgs come before every git command (docs/SECURITY.md §5, plus what keeps the remote from steering git).
var globalArgs = []string{
	"-c", "core.hooksPath=/dev/null",
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "http.followRedirects=false",
	"-c", "submodule.recurse=false",
	"-c", "fetch.recurseSubmodules=false",
	"-c", "transfer.fsckObjects=true",
	"-c", "core.fsmonitor=false",
	"-c", "credential.helper=",
	"-c", "safe.bareRepository=explicit", // a repo's own files never make git read a repository of theirs
}

// Fetch clones repo into dst, which must not exist yet, resolves ref (a branch, a tag or a 40-character commit) to
// a commit that the allowlist grants and checks that commit out. It returns the commit. Git's output, without
// secrets, goes to log.
//
// A branch or tag must be one of the refs the allowlist grants repo (the remote's default branch for an entry
// without refs); a commit, and the commit of a release tag vX.Y.Z, must be reachable from one of them. Anything else
// is an ErrNoRef.
func (f *Fetcher) Fetch(ctx context.Context, repo allow.Repo, ref, dst string, log io.Writer) (string, error) {
	if err := ValidRef(ref); err != nil {
		return "", err
	}
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("fetch: %s already exists", dst)
	}
	refs, err := f.grants(repo)
	if err != nil {
		return "", err
	}
	// Refuse what cannot be granted before going to the network; the default branch's name needs the clone.
	_, release := ReleaseTag(ref)
	if !IsCommit(ref) && !release && !slices.Contains(refs, ref) && !slices.Contains(refs, allow.DefaultBranch) {
		return "", notAllowed(repo, ref, refs)
	}
	ctx, g, done, err := f.session(ctx, repo, dst, log)
	if err != nil {
		return "", err
	}
	defer done()

	url := f.remote(repo)
	if _, err := g.run(ctx, "", "clone", "--filter=blob:none", "--no-checkout", "--quiet", "--", url, dst); err != nil {
		return "", err
	}
	commit, err := f.resolve(ctx, g, dst, repo, ref, refs)
	if err != nil {
		return "", err
	}
	// Only the checkout may fetch: the blobs of the granted commit's tree, which the partial clone left out.
	if _, err := g.lazily().run(ctx, dst, "checkout", "--quiet", "--detach", commit); err != nil {
		return "", err
	}
	head, err := g.run(ctx, dst, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(head) != commit {
		return "", fmt.Errorf("fetch: checked out %q, want %s", strings.TrimSpace(head), commit)
	}
	if err := os.RemoveAll(filepath.Join(dst, ".git")); err != nil {
		return "", fmt.Errorf("fetch: %w", err)
	}
	if err := f.overCap(dst); err != nil {
		return "", err
	}
	return commit, nil
}

// Granted returns nil when the allowlist still grants commit of repo by Fetch's rule (one of the allowed refs reaches
// it), as decided in a partial clone into dst, which must not exist yet; nothing is checked out. A commit it does not
// grant is an ErrNoRef; a repo that cannot be read is another error. Git's output, without secrets, goes to log.
func (f *Fetcher) Granted(ctx context.Context, repo allow.Repo, commit, dst string, log io.Writer) error {
	if !IsCommit(commit) {
		return fmt.Errorf("%w %q: want a 40-character commit", ErrBadRef, commit)
	}
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check: %s already exists", dst)
	}
	refs, err := f.grants(repo)
	if err != nil {
		return err
	}
	ctx, g, done, err := f.session(ctx, repo, dst, log)
	if err != nil {
		return err
	}
	defer done()
	url := f.remote(repo)
	if _, err := g.run(ctx, "", "clone", "--filter=blob:none", "--no-checkout", "--quiet", "--", url, dst); err != nil {
		return err
	}
	_, err = f.resolve(ctx, g, dst, repo, commit, refs)
	return err
}

// grants returns the refs the allowlist grants repo; a repo it does not grant is an ErrNoRef.
func (f *Fetcher) grants(repo allow.Repo) ([]string, error) {
	if f.allow == nil {
		return nil, fmt.Errorf("%w: %s: no allowlist", ErrNoRef, repo)
	}
	refs, err := f.allow.Refs(repo)
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: the allowlist grants %s no ref", ErrNoRef, repo)
	}
	return refs, nil
}

// session prepares the git commands of one clone of repo into dst: the token, an empty HOME beside dst (inside the
// caller's work directory, so a read-only /tmp is fine), the timeout and the size watchdog. done ends it.
func (f *Fetcher) session(ctx context.Context, repo allow.Repo, dst string, log io.Writer) (context.Context, *gitRun,
	func(), error) {
	if log == nil {
		log = io.Discard
	}
	token, err := f.token(repo)
	if err != nil {
		return nil, nil, nil, err
	}
	home, err := os.MkdirTemp(filepath.Dir(dst), ".git-home-")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fetch: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	ctx, stop := f.watch(ctx, dst)
	g := &gitRun{
		bin:     f.git,
		env:     gitEnv(home, token),
		args:    f.protocolArgs(),
		scrub:   scrubber(token),
		log:     log,
		tooBig:  func() bool { return errors.Is(context.Cause(ctx), ErrTooLarge) },
		timeout: f.timeout,
	}
	return ctx, g, func() {
		stop()
		cancel()
		_ = os.RemoveAll(home)
	}, nil
}

// resolve turns ref into a commit of the clone at dir that refs grant: a branch or tag that is one of them, or a
// commit (also the commit of a release tag) that one of them reaches. git runs without lazy fetches here, so a
// commit that no branch or tag of the clone reaches is never asked for.
func (f *Fetcher) resolve(ctx context.Context, g *gitRun, dir string, repo allow.Repo, ref string, refs []string) (string, error) {
	names, tips, err := f.allowedTips(ctx, g, dir, refs)
	if err != nil {
		return "", err
	}
	if !IsCommit(ref) {
		if slices.Contains(names, ref) {
			return f.tip(ctx, g, dir, ref)
		}
		if _, ok := ReleaseTag(ref); !ok {
			return "", notAllowed(repo, ref, refs)
		}
		commit, ok := g.commitOf(ctx, dir, "refs/tags/"+ref)
		switch {
		case !ok && g.tooBig():
			return "", fmt.Errorf("%w: over the cap while reading the tag %s", ErrTooLarge, ref)
		case !ok:
			return "", fmt.Errorf("%w: %s has no tag %q", ErrNoRef, repo, ref)
		case g.reaches(ctx, dir, commit, tips):
			return commit, nil
		}
		return "", fmt.Errorf("%w: the tag %s (commit %s) is not reachable from an allowed ref of %s (%s)", ErrNoRef,
			ref, commit, repo, describe(refs))
	}
	if g.ok(ctx, dir, "cat-file", "-e", ref+"^{commit}") && g.reaches(ctx, dir, ref, tips) {
		return ref, nil
	}
	return "", fmt.Errorf("%w: commit %s is not reachable from an allowed ref of %s (%s)", ErrNoRef, ref, repo,
		describe(refs))
}

// allowedTips returns the names a request may use (the granted refs, plus the default branch's own name when it is
// granted) and the commits the granted refs point at. A granted ref the repo does not have is skipped.
func (f *Fetcher) allowedTips(ctx context.Context, g *gitRun, dir string, refs []string) ([]string, []string, error) {
	names := slices.Clone(refs)
	var tips []string
	for _, ref := range refs {
		commit, err := f.tip(ctx, g, dir, ref)
		if err != nil {
			if g.tooBig() {
				return nil, nil, err
			}
			_, _ = fmt.Fprintf(g.log, "the allowed ref %q is not in the repo\n", ref)
			continue
		}
		if !slices.Contains(tips, commit) {
			tips = append(tips, commit)
		}
		if ref == allow.DefaultBranch {
			out, err := g.run(ctx, dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
			if name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/origin/"); err == nil && ok {
				names = append(names, name)
			}
		}
	}
	return names, tips, nil
}

// tip returns the commit of the branch or tag ref of the clone at dir; branches come first.
func (f *Fetcher) tip(ctx context.Context, g *gitRun, dir, ref string) (string, error) {
	for _, name := range []string{"refs/remotes/origin/" + ref, "refs/tags/" + ref} {
		if commit, ok := g.commitOf(ctx, dir, name); ok {
			return commit, nil
		}
		if g.tooBig() {
			return "", fmt.Errorf("%w: over the cap while reading %s", ErrTooLarge, name)
		}
	}
	return "", fmt.Errorf("%w: %q is neither a branch nor a tag", ErrNoRef, ref)
}

func notAllowed(repo allow.Repo, ref string, refs []string) error {
	return fmt.Errorf("%w: %q is not an allowed ref of %s (%s)", ErrNoRef, ref, repo, describe(refs))
}

// describe lists the granted refs for an error.
func describe(refs []string) string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if r == allow.DefaultBranch {
			r = "the default branch"
		}
		out = append(out, r)
	}
	return "allowed: " + strings.Join(out, ", ")
}

// remote returns the URL of repo: always https, except for the fixture repos of tests.
func (f *Fetcher) remote(repo allow.Repo) string {
	if f.local != "" {
		return "file://" + filepath.Join(f.local, repo.Host, repo.Owner, repo.Name)
	}
	return "https://" + repo.String() + ".git"
}

func (f *Fetcher) protocolArgs() []string {
	args := append([]string{}, globalArgs...)
	if f.local != "" {
		args = append(args, "-c", "protocol.file.allow=always")
	}
	return args
}

// token returns the GitHub token for repo, or "" when there is none or repo is not on github.com.
func (f *Fetcher) token(repo allow.Repo) (string, error) {
	if repo.Host != "github.com" || f.tokenFile == "" || f.local != "" {
		return "", nil
	}
	fh, err := os.Open(f.tokenFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("github token: %w", err)
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxTokenBytes+1))
	if err != nil {
		return "", fmt.Errorf("github token: %w", err)
	}
	if len(data) > maxTokenBytes {
		return "", errors.New("github token: the file is too large")
	}
	tok := strings.TrimSpace(string(data))
	if strings.ContainsAny(tok, "\r\n") {
		return "", errors.New("github token: the file must hold one line")
	}
	return tok, nil
}

// gitEnv is the whole environment of git: no inherited variables but PATH, no system or global config, no prompts,
// no LFS, no lazy fetches (gitRun.lazily lifts that for the checkout), and the token header, when there is one,
// scoped to https://github.com/.
func gitEnv(home, token string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LFS_SKIP_SMUDGE=1",
		"LC_ALL=C",
		noLazyFetch,
	}
	if token == "" {
		return append(env, "GIT_CONFIG_COUNT=0")
	}
	return append(env,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic "+basicAuth(token),
	)
}

func basicAuth(token string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
}

// scrubber hides the token, in every form git could print it.
func scrubber(token string) *strings.Replacer {
	if token == "" {
		return strings.NewReplacer()
	}
	return strings.NewReplacer(basicAuth(token), "[redacted]", token, "[redacted]")
}

// watch cancels ctx with ErrTooLarge once dir grows over a cap.
func (f *Fetcher) watch(ctx context.Context, dir string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(f.poll)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if err := f.overCap(dir); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	return ctx, func() {
		close(done)
		cancel(nil)
	}
}

// overCap returns an ErrTooLarge when dir takes more bytes or holds more files than the caps allow.
func (f *Fetcher) overCap(dir string) error {
	size, files := usage(dir)
	switch {
	case size > f.maxBytes:
		return fmt.Errorf("%w: %d MB, at most %d MB", ErrTooLarge, size>>20, f.maxBytes>>20)
	case files > f.maxFiles:
		return fmt.Errorf("%w: %d files, at most %d", ErrTooLarge, files, f.maxFiles)
	}
	return nil
}

// usage sums the sizes of the regular files under dir and counts its entries: files, links and directories, dir
// itself aside. Entries that vanish while it walks are skipped.
func usage(dir string) (size int64, files int) {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return nil //nolint:nilerr // a file git just renamed or removed
		}
		files++
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size, files
}

// gitRun runs git commands of one fetch.
type gitRun struct {
	bin     string
	env     []string
	args    []string
	scrub   *strings.Replacer
	log     io.Writer
	tooBig  func() bool
	timeout time.Duration
}

// run runs git with args in dir ("" for none) and returns its stdout. Its stderr, scrubbed, goes to the log; on
// failure the error carries the last line of it.
func (g *gitRun) run(ctx context.Context, dir string, args ...string) (string, error) {
	out, msg, err := g.exec(ctx, dir, args...)
	if msg != "" {
		_, _ = fmt.Fprintf(g.log, "git %s: %s\n", args[0], msg)
	}
	if err == nil {
		return out, nil
	}
	switch {
	case g.tooBig():
		return "", fmt.Errorf("%w: over the cap while running git %s", ErrTooLarge, args[0])
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("git %s: timed out after %s", args[0], g.timeout)
	}
	last := msg
	if i := strings.LastIndex(last, "\n"); i >= 0 {
		last = strings.TrimSpace(last[i:])
	}
	if len(last) > 300 {
		last = last[len(last)-300:]
	}
	return "", fmt.Errorf("git %s: %w: %s", args[0], err, last)
}

// lazily returns a copy of g whose git may fetch missing objects from the remote, as a checkout of a partial clone
// must.
func (g *gitRun) lazily() *gitRun {
	c := *g
	c.env = slices.DeleteFunc(slices.Clone(g.env), func(kv string) bool { return kv == noLazyFetch })
	return &c
}

// ok runs git quietly and reports whether it exited 0.
func (g *gitRun) ok(ctx context.Context, dir string, args ...string) bool {
	_, _, err := g.exec(ctx, dir, args...)
	return err == nil
}

// commitOf returns the commit that the ref name (e.g. refs/tags/v1.1.0) of the clone at dir points at, through any
// annotated tags; false when there is no such ref or it names no commit.
func (g *gitRun) commitOf(ctx context.Context, dir, name string) (string, bool) {
	out, err := g.run(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
	commit := strings.TrimSpace(out)
	return commit, err == nil && IsCommit(commit)
}

// reaches reports whether one of the commits tips reaches commit in the clone at dir: the rule that grants a commit
// (git merge-base --is-ancestor, without lazy fetches).
func (g *gitRun) reaches(ctx context.Context, dir, commit string, tips []string) bool {
	for _, tip := range tips {
		if g.ok(ctx, dir, "merge-base", "--is-ancestor", commit, tip) {
			return true
		}
	}
	return false
}

// exec runs one git command and returns its stdout and its scrubbed stderr.
func (g *gitRun) exec(ctx context.Context, dir string, args ...string) (string, string, error) {
	argv := append([]string{}, g.args...)
	if dir != "" {
		argv = append(argv, "-C", dir)
	}
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, g.bin, argv...) //nolint:gosec // G204: a fixed git binary with arguments built here
	cmd.Env = g.env
	cmd.WaitDelay = 5 * time.Second
	var stdout bytes.Buffer
	stderr := &tailBuffer{max: outputTail}
	cmd.Stdout = &limitedWriter{w: &stdout, n: 1 << 20}
	cmd.Stderr = stderr
	err := cmd.Run()
	return stdout.String(), strings.TrimSpace(g.scrub.Replace(stderr.String())), err
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.buf) }

// limitedWriter stops storing after n bytes but keeps accepting writes, so git never blocks on a full pipe.
type limitedWriter struct {
	w io.Writer
	n int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	q := p
	if int64(len(q)) > l.n {
		q = q[:l.n]
	}
	if _, err := l.w.Write(q); err != nil {
		return 0, err
	}
	l.n -= int64(len(q))
	return len(p), nil
}
