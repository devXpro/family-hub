package build

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	"github.com/moby/moby/api/types/image"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

// moduleDir writes a module directory with a Dockerfile and returns it.
func moduleDir(t *testing.T, dockerfile string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600))
	return dir
}

func TestTag(t *testing.T) {
	assert.Equal(t, "fh-mod-school:0123456789ab", Tag("school", commit))
	assert.Equal(t, "fh-mod-school:0123456789ab", Request{Module: "school", Commit: commit}.Image())
	staged := Request{Module: "school", Commit: commit, Stage: "job_abc"}
	assert.Equal(t, "fh-mod-school:0123456789ab-job_abc", staged.Image())
}

func TestArgsAreFixed(t *testing.T) {
	b := New(Config{}, newFakeDocker())
	req := Request{Module: "school", Commit: commit, Context: "/work/src/app"}
	assert.Equal(t, []string{
		"buildx", "build", "--builder", "fh-modules", "--progress=plain",
		"--file", "/work/src/app/Dockerfile",
		"--tag", "fh-mod-school:0123456789ab",
		"--label", "family-hub.module=school",
		"--label", "family-hub.commit=" + commit,
		"--build-arg", "BUILDKIT_SYNTAX=" + DefaultFrontend,
		"--build-arg", "BUILDKIT_CACHE_MOUNT_NS=fh-mod-school/" + commit,
		"--provenance=false", "--sbom=false", "--load",
		"/work/src/app",
	}, b.Args(req, false))
	noCache := b.Args(req, true)
	assert.Equal(t, []string{"--load", "--no-cache", "/work/src/app"}, noCache[len(noCache)-3:])
	req.Stage = "job_abc"
	assert.Equal(t, []string{"--tag", "fh-mod-school:0123456789ab-job_abc"}, b.Args(req, false)[7:9],
		"a staged build goes under its own tag")

	joined := strings.Join(b.Args(req, true), " ")
	for _, forbidden := range []string{"--secret", "--ssh", "--allow", "--network", "--build-context", "--add-host",
		"--cache-to", "--cache-from", "--output", "--push", "--privileged", "network.host", "security.insecure"} {
		assert.NotContains(t, joined, forbidden)
	}
	assert.Contains(t, DefaultFrontend, "docker/dockerfile:1@sha256:")
	assert.Contains(t, DefaultBuildKitImage, "moby/buildkit:v")
	assert.Contains(t, DefaultBuildKitImage, "@sha256:")
}

// A module at a commit has cache mount ids of its own: another module, or the same module at another commit, never
// shares them.
func TestCacheNamespace(t *testing.T) {
	other := strings.Repeat("f", 40)
	assert.Equal(t, "fh-mod-school/"+commit, cacheNamespace("school", commit))
	assert.NotEqual(t, cacheNamespace("school", commit), cacheNamespace("school", other))
	assert.NotEqual(t, cacheNamespace("school", commit), cacheNamespace("notes", commit))
	// An id is "<namespace>/<the mount's id>", and neither a module id nor a commit holds "/".
	assert.False(t, strings.HasPrefix(cacheNamespace("a-b", commit)+"/", cacheNamespace("a", commit)+"/"))
}

func TestBuildRefusals(t *testing.T) {
	good := "FROM alpine\nUSER 1000\n"
	tests := []struct {
		name  string
		setup func(t *testing.T) Request
	}{
		{"bad module id", func(t *testing.T) Request {
			return Request{Module: "../x", Commit: commit, Context: moduleDir(t, good)}
		}},
		{"short commit", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: "abc", Context: moduleDir(t, good)}
		}},
		{"stage that is no plain tag suffix", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, good), Stage: "x:latest"}
		}},
		{"relative context", func(*testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: "src/hello"}
		}},
		{"unclean context", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, good) + "/../x"}
		}},
		{"symlinked context", func(t *testing.T) Request {
			link := filepath.Join(t.TempDir(), "link")
			require.NoError(t, os.Symlink(moduleDir(t, good), link))
			return Request{Module: "hello", Commit: commit, Context: link}
		}},
		{"missing Dockerfile", func(t *testing.T) Request {
			dir := moduleDir(t, good)
			require.NoError(t, os.Remove(filepath.Join(dir, "Dockerfile")))
			return Request{Module: "hello", Commit: commit, Context: dir}
		}},
		{"symlinked Dockerfile", func(t *testing.T) Request {
			dir := moduleDir(t, good)
			require.NoError(t, os.Remove(filepath.Join(dir, "Dockerfile")))
			require.NoError(t, os.Symlink("/etc/hosts", filepath.Join(dir, "Dockerfile")))
			return Request{Module: "hello", Commit: commit, Context: dir}
		}},
		{"symlinked .dockerignore", func(t *testing.T) Request {
			dir := moduleDir(t, good)
			require.NoError(t, os.Symlink("/etc/hosts", filepath.Join(dir, ".dockerignore")))
			return Request{Module: "hello", Commit: commit, Context: dir}
		}},
		{"host network", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nRUN --network=host true\n")}
		}},
		{"secret mount", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nRUN --mount=type=secret,id=x true\n")}
		}},
		{"ssh mount", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nRUN --mount=type=ssh true\n")}
		}},
		{"insecure", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nRUN --security=insecure true\n")}
		}},
		{"device", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nRUN --device=/dev/kvm true\n")}
		}},
		{"remote ADD", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nADD http://169.254.169.254/x /x\n")}
		}},
		{"another frontend", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "# syntax=evil/x\nFROM alpine\n")}
		}},
		{"huge Dockerfile", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, strings.Repeat("#\n", maxDockerfileBytes))}
		}},
		{"a base image through a variable", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "ARG B=alpine\nFROM $B\nUSER 1\n")}
		}},
		{"a base image with ONBUILD triggers", func(t *testing.T) Request {
			return Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM evil/onbuild\nUSER 1\n")}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, d, rec, bases := testBuilder(t, nil)
			bases.triggers = map[string][]string{"evil/onbuild": {"linux/amd64: ONBUILD RUN --device=x true"}}
			_, err := b.Build(t.Context(), tt.setup(t), io.Discard)
			require.ErrorIs(t, err, ErrRefused)
			assert.Empty(t, rec.calls, "a refused build never reaches docker")
			assert.Empty(t, d.took(), "nor the module builder")
		})
	}
}

func TestBuildRefusalNamesTheTriggers(t *testing.T) {
	b, _, _, bases := testBuilder(t, nil)
	bases.triggers = map[string][]string{"golang:onbuild": {"ONBUILD COPY . /go/src/app and 2 more"}}
	_, err := b.Build(t.Context(), Request{Module: "hello", Commit: commit,
		Context: moduleDir(t, "FROM golang:onbuild AS build\nFROM build\nFROM scratch\nUSER 1\n")}, io.Discard)
	require.ErrorIs(t, err, ErrRefused)
	assert.Contains(t, err.Error(), "the base image golang:onbuild has ONBUILD triggers (ONBUILD COPY . /go/src/app and 2 more)")
	assert.Equal(t, []string{"golang:onbuild"}, bases.asked, "stages and scratch are not base images")
}

// A base image that cannot be read fails the build: BuildKit could not pull it either, or it would pass unchecked.
func TestBuildFailsWhenABaseImageCannotBeChecked(t *testing.T) {
	b, _, rec, bases := testBuilder(t, nil)
	bases.err = errors.New("registry-1.docker.io answered 404 Not Found")
	_, err := b.Build(t.Context(), Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nUSER 1\n")}, io.Discard)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRefused)
	assert.Contains(t, err.Error(), "cannot be checked for ONBUILD triggers")
	assert.Empty(t, rec.calls)
}

// A build makes the module builder ready, empties its cache mounts, builds on it alone and empties them again.
func TestBuildRunsDocker(t *testing.T) {
	t.Setenv("FH_CANARY", "leak")
	t.Setenv("BUILDX_BUILDER", "evil")
	t.Setenv("BUILDX_CONFIG", "/tmp/buildx-state")
	b, d, rec, bases := testBuilder(t, func(c *Config) { c.Docker, c.Frontend = "/usr/bin/docker", "docker/dockerfile:1@sha256:abc" })
	dir := moduleDir(t, "# syntax=docker/dockerfile:1\nFROM alpine\nRUN --mount=type=cache,target=/c true\nUSER 1000\n")
	var log strings.Builder
	tag, err := b.Build(t.Context(), Request{Module: "hello", Commit: commit, Context: dir}, &log)
	require.NoError(t, err)
	assert.Equal(t, "fh-mod-hello:0123456789ab", tag)
	assert.Equal(t, []string{"alpine"}, bases.asked)
	build := rec.calls[4]
	assert.Equal(t, []string{"inspect", "create", "inspect", "prune", "build", "prune"}, rec.subcommands())
	assert.Contains(t, build, "--no-cache", "a Dockerfile with a cache mount is built without the layer cache")

	assert.Equal(t, []string{"network create fh-build 10.231.255.0/24", "pull " + DefaultBuildKitImage,
		"create fh-modules", "start fh-modules"}, d.took())
	assert.Contains(t, rec.env, "BUILDX_NO_DEFAULT_ATTESTATIONS=1")
	assert.Contains(t, rec.env, "BUILDX_CONFIG=/tmp/buildx-state")
	env := strings.Join(rec.env, "\n")
	assert.NotContains(t, env, "FH_CANARY")
	assert.NotContains(t, env, "BUILDX_BUILDER")
	for _, want := range []string{"BUILDX_GIT_INFO=0", "BUILDX_GIT_LABELS=0", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.bareRepository", "GIT_CONFIG_VALUE_0=explicit"} {
		assert.Contains(t, rec.env, want, "the build runs with it")
	}
	assert.Equal(t, "the module builder fh-modules is made\n#1 building\n", log.String())

	// The next build finds everything in place; without a cache mount it may use the layer cache. A staged build
	// goes under its stage tag.
	log.Reset()
	staged := Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\nUSER 1000\n"), Stage: "job_abc"}
	tag, err = b.Build(t.Context(), staged, &log)
	require.NoError(t, err)
	assert.Equal(t, "fh-mod-hello:0123456789ab-job_abc", tag)
	build = rec.calls[2]
	assert.Equal(t, []string{"inspect", "prune", "build", "prune"}, rec.subcommands())
	assert.NotContains(t, build, "--no-cache")
	assert.Empty(t, d.took())
	assert.Equal(t, "#1 building\n", log.String())
}

// The build context is the repo's own files (the checkout without .git). buildx's environment keeps it from collecting
// git information there, and any git it starts anyway from taking the context for a bare repository whose
// configuration the repo wrote. The git below runs in a context that looks like one, with buildEnv's environment.
func TestBuildEnvKeepsGitOutOfTheContext(t *testing.T) {
	t.Setenv("GIT_CONFIG_PARAMETERS", "'safe.bareRepository'='all'")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	env := buildEnv()
	for _, want := range []string{"BUILDX_NO_DEFAULT_ATTESTATIONS=1", "BUILDX_GIT_INFO=0", "BUILDX_GIT_LABELS=0",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.bareRepository", "GIT_CONFIG_VALUE_0=explicit"} {
		assert.Contains(t, env, want)
	}
	assert.NotContains(t, strings.Join(env, "\n"), "GIT_CONFIG_PARAMETERS", "nothing of the deployer's own")
	assert.NotContains(t, env, "GIT_CONFIG_COUNT=0")

	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := moduleDir(t, "FROM alpine\n")
	for _, d := range []string{"objects", "refs"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config"),
		[]byte("[core]\n\trepositoryformatversion = 0\n\tbare = true\n[user]\n\tname = repo-marker\n"), 0o600))
	home := t.TempDir()
	gitIn := func(env []string) string {
		cmd := exec.CommandContext(t.Context(), gitBin, "config", "user.name")
		cmd.Dir = dir
		cmd.Env = append(slices.Clone(env), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1")
		out, _ := cmd.CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	without := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "GIT_CONFIG_") })
	require.Equal(t, "repo-marker", gitIn(without), "the premise: git takes such a context for a repository")
	assert.NotContains(t, gitIn(env), "repo-marker", "with buildEnv's environment it reads nothing of the repo's")
}

func TestBuildTimeout(t *testing.T) {
	b, _, rec, _ := testBuilder(t, func(c *Config) { c.Timeout = 1 })
	rec.block = true
	_, err := b.Build(t.Context(), Request{Module: "hello", Commit: commit, Context: moduleDir(t, "FROM alpine\n")}, io.Discard)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
}

func goodImage() image.InspectResponse {
	return image.InspectResponse{
		Size: 50 << 20,
		Config: &dockerspec.DockerOCIImageConfig{ImageConfig: ocispec.ImageConfig{
			User:         "65532:65532",
			ExposedPorts: map[string]struct{}{"8080/tcp": {}},
			Labels:       map[string]string{LabelModule: "hello", LabelCommit: commit, "org.opencontainers.image.title": "x"},
		}},
	}
}

func TestCheckImage(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(img *image.InspectResponse)
		codes []string
	}{
		{"good", func(*image.InspectResponse) {}, nil},
		{"bare port key", func(img *image.InspectResponse) {
			img.Config.ExposedPorts = map[string]struct{}{"8080": {}}
		}, nil},
		{"volume /data is fine", func(img *image.InspectResponse) {
			img.Config.Volumes = map[string]struct{}{"/data": {}}
		}, nil},
		{"root", func(img *image.InspectResponse) { img.Config.User = "" }, []string{"image.user"}},
		{"uid 0", func(img *image.InspectResponse) { img.Config.User = "0:1000" }, []string{"image.user"}},
		{"a name", func(img *image.InspectResponse) { img.Config.User = "nonroot" }, []string{"image.user"}},
		{"a group name", func(img *image.InspectResponse) { img.Config.User = "1000:app" }, []string{"image.user"}},
		{"too large", func(img *image.InspectResponse) { img.Size = MaxImageBytes + 1 }, []string{"image.size"}},
		{"port not exposed", func(img *image.InspectResponse) {
			img.Config.ExposedPorts = map[string]struct{}{"9090/tcp": {}}
		}, []string{"image.port"}},
		{"udp only", func(img *image.InspectResponse) {
			img.Config.ExposedPorts = map[string]struct{}{"8080/udp": {}}
		}, []string{"image.port"}},
		{"compose label", func(img *image.InspectResponse) {
			img.Config.Labels["com.docker.compose.service"] = "hub"
		}, []string{"image.label"}},
		{"own family-hub label", func(img *image.InspectResponse) {
			img.Config.Labels["family-hub.role"] = "db"
		}, []string{"image.label"}},
		{"module label of another module", func(img *image.InspectResponse) {
			img.Config.Labels[LabelModule] = "school"
		}, []string{"image.label"}},
		{"anonymous volume", func(img *image.InspectResponse) {
			img.Config.Volumes = map[string]struct{}{"/var/lib/app": {}}
		}, []string{"image.volume"}},
		{"no config", func(img *image.InspectResponse) { img.Config = nil }, []string{"image.config"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := goodImage()
			tt.edit(&img)
			d := newFakeDocker()
			d.inspect[Tag("hello", commit)] = img
			ps, err := New(Config{}, d).CheckImage(t.Context(), Request{Module: "hello", Commit: commit}, 8080)
			require.NoError(t, err)
			var codes []string
			for _, p := range ps {
				codes = append(codes, p.Code)
				assert.True(t, p.Fatal)
			}
			assert.Equal(t, tt.codes, codes)
		})
	}

	_, err := New(Config{}, newFakeDocker()).CheckImage(t.Context(), Request{Module: "hello", Commit: commit}, 8080)
	require.Error(t, err)
}

// A staged build is checked under its own tag and takes the module's tag only through Promote.
func TestStagedImageIsPromotedAndDiscarded(t *testing.T) {
	d := newFakeDocker()
	b := New(Config{}, d)
	req := Request{Module: "hello", Commit: commit, Stage: "job_abc"}
	d.inspect[req.Image()] = goodImage()

	ps, err := b.CheckImage(t.Context(), req, 8080)
	require.NoError(t, err)
	assert.Empty(t, ps, "the staged image is the one checked")
	ok, err := b.Exists(t.Context(), "hello", commit)
	require.NoError(t, err)
	assert.False(t, ok, "a staged image is not the module's image yet")

	require.NoError(t, b.Promote(t.Context(), req))
	assert.Equal(t, []string{"fh-mod-hello:0123456789ab-job_abc>fh-mod-hello:0123456789ab"}, d.tagged)
	ok, err = b.Exists(t.Context(), "hello", commit)
	require.NoError(t, err)
	assert.True(t, ok)

	require.NoError(t, b.Discard(t.Context(), req))
	assert.Equal(t, []string{"fh-mod-hello:0123456789ab-job_abc"}, d.removed)
	d.removeErr = map[string]error{req.Image(): cerrdefs.ErrNotFound}
	require.NoError(t, b.Discard(t.Context(), req), "a stage tag that is gone already is fine")
	d.removeErr = map[string]error{req.Image(): errors.New("boom")}
	require.Error(t, b.Discard(t.Context(), req))

	d.tagErr = errors.New("boom")
	require.Error(t, b.Promote(t.Context(), req))

	// Without a stage the build went under the module's tag: nothing to move or remove.
	d.tagged, d.removed = nil, nil
	require.NoError(t, b.Promote(t.Context(), Request{Module: "hello", Commit: commit}))
	require.NoError(t, b.Discard(t.Context(), Request{Module: "hello", Commit: commit}))
	assert.Empty(t, d.tagged)
	assert.Empty(t, d.removed)
}

func TestExists(t *testing.T) {
	d := newFakeDocker()
	d.inspect[Tag("hello", commit)] = goodImage()
	b := New(Config{}, d)
	ok, err := b.Exists(t.Context(), "hello", commit)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = b.Exists(t.Context(), "school", commit)
	require.NoError(t, err)
	assert.False(t, ok)

	// The tag holds 12 hex digits: an image under it built from another commit, or for another module, is not the
	// module's.
	sameTag := commit[:12] + strings.Repeat("f", 28)
	ok, err = b.Exists(t.Context(), "hello", sameTag)
	require.NoError(t, err)
	assert.False(t, ok, "another commit with the same 12 digits")
	img := goodImage()
	img.Config.Labels[LabelModule] = "school"
	d.inspect[Tag("hello", commit)] = img
	ok, err = b.Exists(t.Context(), "hello", commit)
	require.NoError(t, err)
	assert.False(t, ok, "another module's labels")
	d.inspect[Tag("hello", commit)] = image.InspectResponse{}
	ok, err = b.Exists(t.Context(), "hello", commit)
	require.NoError(t, err)
	assert.False(t, ok, "no config, no labels")

	d.err = errors.New("daemon down")
	_, err = b.Exists(t.Context(), "hello", commit)
	require.Error(t, err)
}

func TestPrune(t *testing.T) {
	d := newFakeDocker()
	d.list = []image.Summary{
		{RepoTags: []string{"fh-mod-hello:aaaaaaaaaaaa"}},
		{RepoTags: []string{"fh-mod-hello:bbbbbbbbbbbb", "fh-mod-hello-x:cccccccccccc"}},
		{RepoTags: []string{"fh-mod-hello:dddddddddddd"}},
		{RepoTags: []string{"fh-mod-hello:eeeeeeeeeeee"}},
	}
	d.removeErr = map[string]error{"fh-mod-hello:eeeeeeeeeeee": cerrdefs.ErrConflict} // in use by a container
	err := New(Config{}, d).Prune(t.Context(), "hello", "fh-mod-hello:aaaaaaaaaaaa", "fh-mod-hello:dddddddddddd")
	require.NoError(t, err)
	assert.Equal(t, []string{"fh-mod-hello:bbbbbbbbbbbb"}, d.removed)

	d.removeErr = map[string]error{"fh-mod-hello:bbbbbbbbbbbb": errors.New("boom")}
	d.removed = nil
	require.Error(t, New(Config{}, d).Prune(t.Context(), "hello"))
}
