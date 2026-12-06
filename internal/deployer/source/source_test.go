package source

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/allow"
)

func TestValidRef(t *testing.T) {
	tests := []struct {
		ref string
		ok  bool
	}{
		{"main", true},
		{"stable", true},
		{"release/1.2", true},
		{"v1.2.3", true},
		{"0123456789abcdef0123456789abcdef01234567", true},
		{"", false},
		{"-delete", false},
		{"--upload-pack=x", false},
		{"a..b", false},
		{"a//b", false},
		{"main/", false},
		{"main.", false},
		{"main.lock", false},
		{"main^{commit}", false},
		{"HEAD~1", false},
		{"a b", false},
		{"a:b", false},
		{"@{-1}", false},
		{strings.Repeat("a", 201), false},
	}
	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			err := ValidRef(tt.ref)
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, ErrBadRef)
			}
		})
	}
}

func repo(t *testing.T, s string) allow.Repo {
	t.Helper()
	r, err := allow.ParseRepo(s)
	require.NoError(t, err)
	return r
}

func TestRemoteIsHTTPSInProduction(t *testing.T) {
	f := New(Config{}, nil)
	assert.Equal(t, "https://github.com/example/notes.git", f.remote(repo(t, "github.com/example/notes")))
	args := strings.Join(f.protocolArgs(), " ")
	for _, want := range []string{
		"core.hooksPath=/dev/null", "protocol.allow=never", "protocol.https.allow=always",
		"submodule.recurse=false", "http.followRedirects=false", "-c safe.bareRepository=explicit",
	} {
		assert.Contains(t, args, want)
	}
	assert.NotContains(t, args, "protocol.file")

	local := New(Config{}, nil, WithLocalRepos("/fixtures"))
	assert.Equal(t, "file:///fixtures/github.com/example/notes", local.remote(repo(t, "github.com/example/notes")))
	assert.Contains(t, strings.Join(local.protocolArgs(), " "), "protocol.file.allow=always")
}

func TestGitEnv(t *testing.T) {
	t.Setenv("FH_CANARY", "leak")
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.hookspath'='/evil'")

	env := gitEnv("/home", "")
	joined := strings.Join(env, "\n")
	assert.NotContains(t, joined, "FH_CANARY")
	assert.NotContains(t, joined, "GIT_CONFIG_PARAMETERS")
	assert.Contains(t, env, "GIT_CONFIG_NOSYSTEM=1")
	assert.Contains(t, env, "GIT_CONFIG_GLOBAL=/dev/null")
	assert.Contains(t, env, "GIT_TERMINAL_PROMPT=0")
	assert.Contains(t, env, "GIT_CONFIG_COUNT=0")

	env = gitEnv("/home", "ghp_secret")
	assert.Contains(t, env, "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader")
	assert.Contains(t, env, "GIT_CONFIG_VALUE_0=Authorization: Basic "+basicAuth("ghp_secret"))
	assert.NotContains(t, strings.Join(env, "\n"), "ghp_secret", "the token is only sent base64-encoded in the header")
}

func TestToken(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	good := write("good", "ghp_abc\n")
	tests := []struct {
		name    string
		file    string
		repo    string
		opts    []Option
		want    string
		wantErr bool
	}{
		{"github", good, "github.com/example/notes", nil, "ghp_abc", false},
		{"another host never gets it", good, "gitlab.com/example/notes", nil, "", false},
		{"no file", filepath.Join(dir, "missing"), "github.com/example/notes", nil, "", false},
		{"no file configured", "", "github.com/example/notes", nil, "", false},
		{"two lines", write("two", "a\nb\n"), "github.com/example/notes", nil, "", true},
		{"too large", write("large", strings.Repeat("a", maxTokenBytes+1)), "github.com/example/notes", nil, "", true},
		{"fixture repos", good, "github.com/example/notes", []Option{WithLocalRepos(dir)}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := New(Config{TokenFile: tt.file}, nil, tt.opts...)
			got, err := f.token(repo(t, tt.repo))
			if tt.wantErr {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "ghp_abc")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestScrubber(t *testing.T) {
	s := scrubber("ghp_abc")
	out := s.Replace("token ghp_abc and header " + basicAuth("ghp_abc"))
	assert.Equal(t, "token [redacted] and header [redacted]", out)
	assert.Equal(t, "plain", scrubber("").Replace("plain"))
}

func TestTailBufferAndLimitedWriter(t *testing.T) {
	tb := &tailBuffer{max: 4}
	_, _ = tb.Write([]byte("abc"))
	_, _ = tb.Write([]byte("defg"))
	assert.Equal(t, "defg", tb.String())

	var sb strings.Builder
	lw := &limitedWriter{w: &sb, n: 3}
	n, err := lw.Write([]byte("hello"))
	require.NoError(t, err)
	assert.Equal(t, 5, n)
	n, err = lw.Write([]byte("more"))
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assert.Equal(t, "hel", sb.String())
}

func TestUsage(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a"), make([]byte, 10), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "b"), make([]byte, 5), 0o600))
	require.NoError(t, os.Symlink("/etc/hosts", filepath.Join(dir, "link")))
	size, files := usage(dir)
	assert.Equal(t, int64(15), size, "only regular files take bytes; a link is not followed")
	assert.Equal(t, 4, files, "a, sub, sub/b and link")
	size, files = usage(filepath.Join(dir, "missing"))
	assert.Zero(t, size)
	assert.Zero(t, files)
}

// The watchdog stops git as soon as the checkout grows over the cap.
func TestWatchCancelsOverTheCap(t *testing.T) {
	f := New(Config{}, nil, WithMaxBytes(10))
	f.poll = time.Millisecond
	dir := t.TempDir()
	ctx, stop := f.watch(t.Context(), dir)
	defer stop()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "big"), make([]byte, 11), 0o600))
	select {
	case <-ctx.Done():
		assert.ErrorIs(t, context.Cause(ctx), ErrTooLarge)
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not fire")
	}

	ctx, stop = f.watch(t.Context(), t.TempDir())
	stop()
	<-ctx.Done()
	assert.NotErrorIs(t, context.Cause(ctx), ErrTooLarge, "stopping the watchdog is not an error of size")
}

// Empty files take no bytes, but each one counts against the cap on files.
func TestWatchCancelsOverTheFileCap(t *testing.T) {
	assert.Equal(t, 20000, New(Config{}, nil).maxFiles)
	f := New(Config{}, nil, WithMaxFiles(3))
	f.poll = time.Millisecond
	dir := t.TempDir()
	ctx, stop := f.watch(t.Context(), dir)
	defer stop()
	for _, name := range []string{"a", "b", "c", "d"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	select {
	case <-ctx.Done():
		require.ErrorIs(t, context.Cause(ctx), ErrTooLarge)
		assert.Contains(t, context.Cause(ctx).Error(), "4 files, at most 3")
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not fire")
	}
}

func TestFetchRefusesBadInput(t *testing.T) {
	f := New(Config{}, grants{"github.com/example/notes": {"main"}})
	_, err := f.Fetch(t.Context(), repo(t, "github.com/example/notes"), "--upload-pack=touch /tmp/x", filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorIs(t, err, ErrBadRef)

	dst := t.TempDir() // exists already
	_, err = f.Fetch(t.Context(), repo(t, "github.com/example/notes"), "main", dst, nil)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrBadRef))
}

// grants is a fake allowlist: repo -> the refs it grants.
type grants map[string][]string

func (g grants) Refs(r allow.Repo) ([]string, error) { return g[r.String()], nil }

type brokenAllowlist struct{}

func (brokenAllowlist) Refs(allow.Repo) ([]string, error) {
	return nil, errors.New("allowlist: damaged")
}

// What the allowlist cannot grant is refused before git runs: the git binary here does not exist, so any attempt
// to reach the network would fail with another error.
func TestFetchRefusesUngrantedBeforeTheNetwork(t *testing.T) {
	notes := repo(t, "github.com/example/notes")
	commit := "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name  string
		allow Allowlist
		ref   string
		want  string
	}{
		{"no allowlist", nil, "main", "no allowlist"},
		{"repo not granted", grants{"github.com/example/school-module": {"main"}}, commit, "grants github.com/example/notes no ref"},
		{"branch not granted", grants{"github.com/example/notes": {"main", "stable"}}, "feature",
			`"feature" is not an allowed ref of github.com/example/notes (allowed: main, stable)`},
		{"tag not granted", grants{"github.com/example/notes": {"main"}}, "v1", "not an allowed ref"},
		{"a prerelease is no release tag", grants{"github.com/example/notes": {"main"}}, "v1.1.0-rc1", "not an allowed ref"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := New(Config{Git: "/nonexistent/git"}, tt.allow)
			_, err := f.Fetch(t.Context(), notes, tt.ref, filepath.Join(t.TempDir(), "src"), nil)
			require.ErrorIs(t, err, ErrNoRef)
			assert.ErrorContains(t, err, tt.want)
		})
	}

	_, err := New(Config{Git: "/nonexistent/git"}, brokenAllowlist{}).
		Fetch(t.Context(), notes, "main", filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorContains(t, err, "damaged", "a damaged allowlist fails closed")

	// A granted ref gets as far as git, and so does a release tag: its commit is checked in the clone.
	for _, ref := range []string{"main", "v1.1.0"} {
		_, err = New(Config{Git: "/nonexistent/git"}, grants{"github.com/example/notes": {"main"}}).
			Fetch(t.Context(), notes, ref, filepath.Join(t.TempDir(), "src"), nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrNoRef, ref)
	}

	// Releases needs a repo the allowlist grants, too.
	_, err = New(Config{Git: "/nonexistent/git"}, grants{"github.com/example/school-module": {"main"}}).
		Releases(t.Context(), notes, filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorIs(t, err, ErrNoRef)
	_, err = New(Config{Git: "/nonexistent/git"}, grants{"github.com/example/notes": {"main"}}).
		Releases(t.Context(), notes, t.TempDir(), nil)
	require.ErrorContains(t, err, "already exists")

	// So does the check of a recorded commit; it takes only a commit, and a repo without grants never reaches git.
	granted := New(Config{Git: "/nonexistent/git"}, grants{"github.com/example/notes": {"main"}})
	require.ErrorIs(t, granted.Granted(t.Context(), notes, "main", filepath.Join(t.TempDir(), "src"), nil), ErrBadRef)
	require.ErrorContains(t, granted.Granted(t.Context(), notes, commit, t.TempDir(), nil), "already exists")
	err = New(Config{Git: "/nonexistent/git"}, grants{"github.com/example/school-module": {"main"}}).
		Granted(t.Context(), notes, commit, filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorIs(t, err, ErrNoRef)
	err = granted.Granted(t.Context(), notes, commit, filepath.Join(t.TempDir(), "src"), nil)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoRef, "a repo that cannot be read is no answer")
}

// Only the checkout may fetch missing objects; every other git command runs with lazy fetches off.
func TestLazyFetchOnlyForTheCheckout(t *testing.T) {
	g := &gitRun{env: gitEnv("/home", "")}
	assert.Contains(t, g.env, "GIT_NO_LAZY_FETCH=1")
	l := g.lazily()
	assert.NotContains(t, l.env, "GIT_NO_LAZY_FETCH=1")
	assert.Contains(t, g.env, "GIT_NO_LAZY_FETCH=1", "lazily leaves the original alone")
	assert.Len(t, l.env, len(g.env)-1)
}
