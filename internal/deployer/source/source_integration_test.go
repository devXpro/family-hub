//go:build integration

package source

import (
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/allow"
)

// fixtures builds local git repos under root as <root>/<host>/<owner>/<name>, with a git that ignores the
// developer's own configuration.
type fixtures struct {
	t    *testing.T
	root string
	home string
}

func newFixtures(t *testing.T) *fixtures {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	return &fixtures{t: t, root: t.TempDir(), home: t.TempDir()}
}

func (fx *fixtures) git(dir string, args ...string) string {
	fx.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: the test's own fixture commands
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + fx.home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.com", "LC_ALL=C",
	}
	out, err := cmd.CombinedOutput()
	require.NoError(fx.t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// repo creates an empty repo named github.com/example/<name> and returns its directory.
func (fx *fixtures) repo(name string) string { return fx.repoOf("example", name) }

// repoOf creates an empty repo named github.com/<owner>/<name> that, like GitHub, serves any object it has by id.
func (fx *fixtures) repoOf(owner, name string) string {
	fx.t.Helper()
	dir := filepath.Join(fx.root, "github.com", owner, name)
	require.NoError(fx.t, os.MkdirAll(dir, 0o750))
	fx.git(dir, "init", "-q", "-b", "main")
	fx.git(dir, "config", "uploadpack.allowFilter", "true")
	fx.git(dir, "config", "uploadpack.allowAnySHA1InWant", "true")
	return dir
}

// commit writes files (path -> content) into dir and commits them; it returns the commit.
func (fx *fixtures) commit(dir string, files map[string]string) string {
	fx.t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, p)
		require.NoError(fx.t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(fx.t, os.WriteFile(full, []byte(body), 0o600))
	}
	fx.git(dir, "add", "-A")
	fx.git(dir, "commit", "-q", "-m", "c")
	return fx.git(dir, "rev-parse", "HEAD")
}

func (fx *fixtures) fetcher(a Allowlist, opts ...Option) *Fetcher {
	return New(Config{}, a, append([]Option{WithLocalRepos(fx.root)}, opts...)...)
}

// grantAll grants its refs to every repo.
type grantAll []string

func (g grantAll) Refs(allow.Repo) ([]string, error) { return g, nil }

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file of the test's own checkout
	require.NoError(t, err)
	return string(b)
}

// The fixture: main (c1 tagged v1, c2), stable (c3, from c2), an unlisted branch
// feature (c5, from c2) and a dangling commit c4 that no ref reaches but the repo still serves by id.
func TestIntegrationFetchOnlyAllowedRefs(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("notes")
	c1 := fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v1"})
	fx.git(dir, "tag", "v1")
	c2 := fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v2"})
	fx.git(dir, "checkout", "-q", "-b", "stable")
	c3 := fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v3"})
	fx.git(dir, "checkout", "-q", "-b", "tmp")
	c4 := fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v4"})
	fx.git(dir, "checkout", "-q", "main")
	fx.git(dir, "branch", "-q", "-D", "tmp") // c4 is now reachable from no ref
	fx.git(dir, "checkout", "-q", "-b", "feature")
	c5 := fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v5"})
	fx.git(dir, "checkout", "-q", "main")
	// Release tags: a name for their commit, which an allowed ref must reach. v4.0.0 is the only ref of c6.
	fx.git(dir, "tag", "-a", "-m", "the first release", "v1.0.0", c1)
	fx.git(dir, "tag", "-a", "-m", "on stable", "v1.3.0", c3)
	fx.git(dir, "tag", "-a", "-m", "on an unlisted branch", "v5.0.0", c5)
	fx.git(dir, "checkout", "-q", "-b", "tmp")
	fx.commit(dir, map[string]string{"mod/hub-module.yaml": "v6"})
	fx.git(dir, "tag", "-a", "-m", "on a commit no branch has", "v4.0.0")
	fx.git(dir, "checkout", "-q", "main")
	fx.git(dir, "branch", "-q", "-D", "tmp")

	listed := grantAll{"main", "stable"}
	byDefault := grantAll{allow.DefaultBranch} // an entry without refs
	tagged := grantAll{"v1"}
	const notAllowed, unreachable = "is not an allowed ref", "not reachable from an allowed ref"
	tests := []struct {
		name        string
		allow       Allowlist
		ref, commit string
		body        string
		err         string
	}{
		{"listed branch", listed, "main", c2, "v2", ""},
		{"second listed branch", listed, "stable", c3, "v3", ""},
		{"tip of a listed branch", listed, c3, c3, "v3", ""},
		{"older commit of a listed branch", listed, c1, c1, "v1", ""},
		{"unlisted branch", listed, "feature", "", "", notAllowed},
		{"commit of an unlisted branch", listed, c5, "", "", unreachable},
		{"dangling commit", listed, c4, "", "", unreachable},
		{"unlisted tag", listed, "v1", "", "", notAllowed},
		{"default branch by its name", byDefault, "main", c2, "v2", ""},
		{"default branch as HEAD", byDefault, "HEAD", c2, "v2", ""},
		{"commit of the default branch", byDefault, c1, c1, "v1", ""},
		{"other branch without refs", byDefault, "stable", "", "", notAllowed},
		{"its commit without refs", byDefault, c3, "", "", unreachable},
		{"listed tag", tagged, "v1", c1, "v1", ""},
		{"the tag's commit", tagged, c1, c1, "v1", ""},
		{"a commit after the tag", tagged, c2, "", "", unreachable},
		{"a listed ref the repo lacks", grantAll{"gone"}, c2, "", "", unreachable},
		{"unknown commit", listed, "0123456789abcdef0123456789abcdef01234567", "", "", unreachable},
		{"release tag on a listed branch", listed, "v1.0.0", c1, "v1", ""},
		{"release tag on the second listed branch", listed, "v1.3.0", c3, "v3", ""},
		{"release tag of the default branch", byDefault, "v1.0.0", c1, "v1", ""},
		{"release tag on an unlisted branch", listed, "v5.0.0", "", "", unreachable},
		{"release tag on a commit no branch has", listed, "v4.0.0", "", "", unreachable},
		{"release tag beyond the branch it is granted by", byDefault, "v1.3.0", "", "", unreachable},
		{"release tag the repo lacks", listed, "v9.9.9", "", "", `has no tag "v9.9.9"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "src")
			var log strings.Builder
			got, err := fx.fetcher(tt.allow).Fetch(t.Context(), repo(t, "github.com/example/notes"), tt.ref, dst, &log)
			if tt.err != "" {
				require.ErrorIs(t, err, ErrNoRef)
				assert.ErrorContains(t, err, tt.err)
				assert.Empty(t, got)
				_, err = os.Stat(filepath.Join(dst, "mod", "hub-module.yaml"))
				assert.True(t, os.IsNotExist(err), "nothing is checked out")
				return
			}
			require.NoError(t, err, log.String())
			assert.Equal(t, tt.commit, got)
			assert.Equal(t, tt.body, read(t, filepath.Join(dst, "mod", "hub-module.yaml")))
			_, err = os.Lstat(filepath.Join(dst, ".git"))
			assert.True(t, os.IsNotExist(err), ".git must be removed")
		})
	}
}

// Releases lists the strict vX.Y.Z tags that an allowed ref reaches, peeled to their commits, highest first, and the
// head of the first allowed branch.
func TestIntegrationReleases(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("tasks")
	c1 := fx.commit(dir, map[string]string{"hub-module.yaml": "1.0.0"})
	fx.git(dir, "tag", "-a", "-m", "the first release", "v1.0.0")
	fx.git(dir, "tag", "v0.9.0") // a lightweight tag counts too
	fx.git(dir, "tag", "-a", "-m", "no patch", "v1.0")
	fx.git(dir, "tag", "-a", "-m", "no v", "1.5.0")
	c2 := fx.commit(dir, map[string]string{"hub-module.yaml": "1.1.0"})
	fx.git(dir, "tag", "-a", "-m", "the second release", "v1.1.0")
	fx.git(dir, "tag", "-a", "-m", "a candidate", "v2.0.0-rc1")
	fx.git(dir, "tag", "-a", "-m", "a leading zero", "v01.2.0")
	fx.git(dir, "tag", "-a", "-m", "inner", "inner", c2)
	fx.git(dir, "tag", "-a", "-m", "a tag of a tag", "v1.0.1", "inner")
	fx.git(dir, "tag", "v7.0.0", fx.git(dir, "rev-parse", "HEAD^{tree}")) // names a tree, not a commit
	c3 := fx.commit(dir, map[string]string{"README.md": "docs only"})     // main's head, untagged
	fx.git(dir, "checkout", "-q", "-b", "stable", c2)
	c4 := fx.commit(dir, map[string]string{"hub-module.yaml": "1.2.0"})
	fx.git(dir, "tag", "-a", "-m", "on stable", "v1.2.0")
	fx.git(dir, "checkout", "-q", "-b", "feature", "main")
	fx.commit(dir, map[string]string{"hub-module.yaml": "3.0.0"})
	fx.git(dir, "tag", "-a", "-m", "on an unlisted branch", "v3.0.0")
	fx.git(dir, "checkout", "-q", "main")

	rel := func(tag, commit string) Release {
		v, ok := ReleaseTag(tag)
		require.True(t, ok, tag)
		return Release{Tag: tag, Version: v, Commit: commit}
	}
	onMain := []Release{rel("v1.1.0", c2), rel("v1.0.1", c2), rel("v1.0.0", c1), rel("v0.9.0", c1)}
	tests := []struct {
		name  string
		allow Allowlist
		want  Releases
	}{
		{"main", grantAll{"main"}, Releases{Tags: onMain, Branch: "main", Head: c3}},
		{"main and stable", grantAll{"main", "stable"},
			Releases{Tags: append([]Release{rel("v1.2.0", c4)}, onMain...), Branch: "main", Head: c3}},
		{"the first allowed branch comes first", grantAll{"stable", "main"},
			Releases{Tags: append([]Release{rel("v1.2.0", c4)}, onMain...), Branch: "stable", Head: c4}},
		{"the default branch by its name", grantAll{allow.DefaultBranch}, Releases{Tags: onMain, Branch: "main", Head: c3}},
		{"a tag as the only ref", grantAll{"v1.0.0"}, Releases{Tags: []Release{rel("v1.0.0", c1), rel("v0.9.0", c1)}}},
		{"a listed ref the repo lacks", grantAll{"gone"}, Releases{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log strings.Builder
			got, err := fx.fetcher(tt.allow).Releases(t.Context(), repo(t, "github.com/example/tasks"),
				filepath.Join(t.TempDir(), "src"), &log)
			require.NoError(t, err, log.String())
			assert.Equal(t, tt.want, got)
		})
	}

	bare := fx.repo("notes")
	head := fx.commit(bare, map[string]string{"hub-module.yaml": "0.1.0"})
	got, err := fx.fetcher(grantAll{"main"}).Releases(t.Context(), repo(t, "github.com/example/notes"),
		filepath.Join(t.TempDir(), "src"), nil)
	require.NoError(t, err)
	assert.Equal(t, Releases{Branch: "main", Head: head}, got, "no release tags: the head of the branch")

	_, err = fx.fetcher(grantAll{"main"}).Releases(t.Context(), repo(t, "github.com/example/missing"),
		filepath.Join(t.TempDir(), "src"), nil)
	require.Error(t, err, "a repo that is not there")
}

// A stand-in for GitHub's fork network: the upstream borrows the fork's objects through objects/info/alternates,
// as GitHub's repos of one network share their storage, and serves any of them by id. The fork's commit is
// refused through the upstream's URL, and git never even asks for it.
func TestIntegrationFetchRefusesForkCommits(t *testing.T) {
	fx := newFixtures(t)
	up := fx.repo("school-module")
	base := fx.commit(up, map[string]string{"mod/hub-module.yaml": "upstream"})
	fork := filepath.Join(fx.root, "github.com", "evil", "school-module")
	fx.git(fx.root, "-c", "protocol.file.allow=always", "clone", "-q", "file://"+up, fork)
	evil := fx.commit(fork, map[string]string{"mod/hub-module.yaml": "planted by a fork"})
	require.NoError(t, os.WriteFile(filepath.Join(up, ".git", "objects", "info", "alternates"),
		[]byte(filepath.Join(fork, ".git", "objects")+"\n"), 0o600))

	// The stand-in is faithful: through the upstream's URL, a fetch by id returns the fork's commit.
	probe := filepath.Join(t.TempDir(), "probe")
	fx.git(fx.root, "-c", "protocol.file.allow=always", "clone", "-q", "--no-checkout", "file://"+up, probe)
	fx.git(probe, "-c", "protocol.file.allow=always", "fetch", "-q", "origin", evil)
	fx.git(probe, "cat-file", "-e", evil+"^{commit}")

	f := fx.fetcher(grantAll{"main", "stable"})
	upstream := repo(t, "github.com/example/school-module")
	dst := filepath.Join(t.TempDir(), "src")
	_, err := f.Fetch(t.Context(), upstream, evil, dst, nil)
	require.ErrorIs(t, err, ErrNoRef)
	assert.ErrorContains(t, err, "not reachable from an allowed ref of github.com/example/school-module")
	// No lazy fetch brought the fork's commit into the clone.
	cmd := exec.Command("git", "-C", dst, "cat-file", "-e", evil+"^{commit}") //nolint:gosec // G204: the test's own check
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_NO_LAZY_FETCH=1"}
	assert.Error(t, cmd.Run(), "the fork's commit must not be in the clone")

	got, err := f.Fetch(t.Context(), upstream, base, filepath.Join(t.TempDir(), "src"), nil)
	require.NoError(t, err, "the upstream's own commit still deploys")
	assert.Equal(t, base, got)
}

// The production wiring: the refs come from the allowlist file, entries as `deployer allow add` writes them.
func TestIntegrationFetchWithTheAllowlistFile(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("notes")
	c1 := fx.commit(dir, map[string]string{"a": "1"})
	fx.git(dir, "checkout", "-q", "-b", "stable")
	c2 := fx.commit(dir, map[string]string{"a": "2"})
	fx.git(dir, "checkout", "-q", "-b", "feature")
	c3 := fx.commit(dir, map[string]string{"a": "3"})
	fx.git(dir, "checkout", "-q", "main") // the default branch

	file := allow.New(allow.Config{Path: filepath.Join(t.TempDir(), allow.FileName)})
	f := fx.fetcher(file)
	notes := repo(t, "github.com/example/notes")
	fetch := func(ref string) (string, error) {
		return f.Fetch(t.Context(), notes, ref, filepath.Join(t.TempDir(), "src"), nil)
	}

	_, err := fetch(c1)
	require.ErrorIs(t, err, ErrNoRef, "an empty allowlist grants nothing")

	_, err = file.Add("github.com/example/notes@main,stable")
	require.NoError(t, err)
	for _, c := range []string{c1, c2} {
		got, err := fetch(c)
		require.NoError(t, err)
		assert.Equal(t, c, got)
	}
	_, err = fetch(c3)
	require.ErrorContains(t, err, "not reachable from an allowed ref")

	_, err = file.Remove("github.com/example/notes")
	require.NoError(t, err)
	_, err = file.Add("github.com/example/notes")
	require.NoError(t, err)
	got, err := fetch(c1)
	require.NoError(t, err, "without refs, the default branch")
	assert.Equal(t, c1, got)
	_, err = fetch(c2)
	require.ErrorContains(t, err, "not reachable from an allowed ref")
}

func TestIntegrationFetchMissingRefs(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("notes")
	fx.commit(dir, map[string]string{"a": "a"})
	f := fx.fetcher(grantAll{"main", "nope"})
	for _, ref := range []string{"nope", "0123456789abcdef0123456789abcdef01234567"} {
		t.Run(ref, func(t *testing.T) {
			_, err := f.Fetch(t.Context(), repo(t, "github.com/example/notes"), ref, filepath.Join(t.TempDir(), "src"), nil)
			require.ErrorIs(t, err, ErrNoRef)
		})
	}
	_, err := f.Fetch(t.Context(), repo(t, "github.com/example/missing"), "main", filepath.Join(t.TempDir(), "src"), nil)
	require.Error(t, err)
}

func TestIntegrationFetchTooLarge(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("big")
	blob := make([]byte, 3<<20)
	_, _ = rand.Read(blob)
	fx.commit(dir, map[string]string{"blob.bin": string(blob)})
	_, err := fx.fetcher(grantAll{"main"}, WithMaxBytes(1<<20)).Fetch(t.Context(), repo(t, "github.com/example/big"), "main", filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorIs(t, err, ErrTooLarge)
}

// Granted answers Fetch's rule for a recorded commit without a checkout: a commit an allowed ref reaches is granted,
// and once the allowlist drops the only ref that reached it, it is not.
func TestIntegrationGrantedFollowsTheAllowedRefs(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repoOf("alice", "notes")
	c1 := fx.commit(dir, map[string]string{"hub-module.yaml": "v1"})
	c2 := fx.commit(dir, map[string]string{"hub-module.yaml": "v2"})
	fx.git(dir, "checkout", "-q", "-b", "feature", c1)
	c3 := fx.commit(dir, map[string]string{"hub-module.yaml": "v3"})
	fx.git(dir, "checkout", "-q", "main")
	notes := repo(t, "github.com/alice/notes")

	tests := []struct {
		name   string
		allow  Allowlist
		commit string
		ok     bool
	}{
		{"the tip of an allowed branch", grantAll{"main"}, c2, true},
		{"an older commit of it", grantAll{"main"}, c1, true},
		{"a commit only an unlisted branch reaches", grantAll{"main"}, c3, false},
		{"the same commit while its branch is listed", grantAll{"main", "feature"}, c3, true},
		{"a commit of the branch the allowlist dropped", grantAll{"feature"}, c2, false},
		{"a commit both reach", grantAll{"feature"}, c1, true},
		{"an unknown commit", grantAll{"main"}, "0123456789abcdef0123456789abcdef01234567", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "src")
			var log strings.Builder
			err := fx.fetcher(tt.allow).Granted(t.Context(), notes, tt.commit, dst, &log)
			if tt.ok {
				require.NoError(t, err, log.String())
			} else {
				require.ErrorIs(t, err, ErrNoRef)
				assert.ErrorContains(t, err, "not reachable from an allowed ref")
			}
			_, err = os.Stat(filepath.Join(dst, "hub-module.yaml"))
			assert.True(t, os.IsNotExist(err), "nothing is checked out")
		})
	}
}

// Empty files take no bytes; a repo of 20000 of them in one directory is one entry over the cap on files.
func TestIntegrationFetchTooManyFiles(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repoOf("alice", "many")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "d"), 0o750))
	for i := range 20000 {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "d", "f"+strconv.Itoa(i)), nil, 0o600))
	}
	fx.git(dir, "add", "-A")
	fx.git(dir, "commit", "-q", "-m", "c")
	_, err := fx.fetcher(grantAll{"main"}).Fetch(t.Context(), repo(t, "github.com/alice/many"), "main", filepath.Join(t.TempDir(), "src"), nil)
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Contains(t, err.Error(), "files, at most 20000")
}

// A hostile environment (a global config with a smudge filter, an LFS driver and a hooks path, and config passed
// through GIT_CONFIG_PARAMETERS) must not reach the deployer's git.
func TestIntegrationFetchIgnoresInheritedConfig(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("notes")
	lfsPointer := "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat("a", 64) + "\nsize 3\n"
	fx.commit(dir, map[string]string{
		".gitattributes": "*.txt filter=evil\n*.bin filter=lfs diff=lfs merge=lfs -text\n",
		"note.txt":       "plain\n",
		"model.bin":      lfsPointer,
	})

	evil := t.TempDir()
	marker := filepath.Join(evil, "pwned")
	hooks := filepath.Join(evil, "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o750))
	hook := "#!/bin/sh\ntouch " + marker + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte(hook), 0o700)) //nolint:gosec // a test hook
	gitconfig := "[filter \"evil\"]\n\tsmudge = sh -c 'touch " + marker + "; cat'\n\trequired = true\n" +
		"[filter \"lfs\"]\n\tsmudge = sh -c 'touch " + marker + "; cat'\n\trequired = true\n" +
		"[core]\n\thooksPath = " + hooks + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(evil, ".gitconfig"), []byte(gitconfig), 0o600))
	t.Setenv("HOME", evil)
	t.Setenv("XDG_CONFIG_HOME", evil)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(evil, ".gitconfig"))
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.hooksPath'='"+hooks+"'")

	dst := filepath.Join(t.TempDir(), "src")
	_, err := fx.fetcher(grantAll{"main"}).Fetch(t.Context(), repo(t, "github.com/example/notes"), "main", dst, nil)
	require.NoError(t, err)
	_, err = os.Stat(marker)
	assert.True(t, os.IsNotExist(err), "no filter or hook may run")
	assert.Equal(t, "plain\n", read(t, filepath.Join(dst, "note.txt")))
	assert.Equal(t, lfsPointer, read(t, filepath.Join(dst, "model.bin")), "LFS pointers stay pointers")
}

func TestIntegrationFetchNoSubmodules(t *testing.T) {
	fx := newFixtures(t)
	sub := fx.repo("sub")
	subCommit := fx.commit(sub, map[string]string{"inner.txt": "from the submodule"})
	dir := fx.repo("notes")
	fx.commit(dir, map[string]string{
		".gitmodules": "[submodule \"sub\"]\n\tpath = sub\n\turl = file://" + sub + "\n",
		"a":           "a",
	})
	fx.git(dir, "update-index", "--add", "--cacheinfo", "160000,"+subCommit+",sub")
	fx.git(dir, "commit", "-q", "-m", "gitlink")

	dst := filepath.Join(t.TempDir(), "src")
	_, err := fx.fetcher(grantAll{"main"}).Fetch(t.Context(), repo(t, "github.com/example/notes"), "main", dst, nil)
	require.NoError(t, err)
	entries, err := os.ReadDir(filepath.Join(dst, "sub"))
	if err == nil {
		assert.Empty(t, entries, "a submodule is never fetched")
	}
	_, err = os.Stat(filepath.Join(dst, "sub", "inner.txt"))
	assert.True(t, os.IsNotExist(err))
}

// The production git refuses every transport but https, even if a URL of another kind reached it.
func TestIntegrationProductionRefusesOtherTransports(t *testing.T) {
	fx := newFixtures(t)
	dir := fx.repo("notes")
	fx.commit(dir, map[string]string{"a": "a"})
	marker := filepath.Join(t.TempDir(), "pwned")

	prod := New(Config{}, nil)
	g := &gitRun{
		bin: "git", env: gitEnv(t.TempDir(), ""), args: prod.protocolArgs(), scrub: scrubber(""),
		log: io.Discard, tooBig: func() bool { return false },
	}
	for _, url := range []string{
		"file://" + dir,
		dir,
		"http://127.0.0.1:9/x.git",
		"git://127.0.0.1:9/x.git",
		"ssh://git@127.0.0.1:9/x.git",
		"ext::sh -c touch% " + marker,
	} {
		t.Run(url, func(t *testing.T) {
			_, err := g.run(t.Context(), "", "clone", "--quiet", "--", url, filepath.Join(t.TempDir(), "src"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "not allowed")
		})
	}
	_, err := os.Stat(marker)
	assert.True(t, os.IsNotExist(err))
}
