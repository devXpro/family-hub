package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/source"
	"github.com/devXpro/family-hub/pkg/contract"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

const manifest = `contract: 1
id: hello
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
`

const dockerfile = "FROM alpine:3.21\nUSER 1000\nEXPOSE 8080\n"

// fakeFetcher "checks out" files and symlinks instead of running git.
type fakeFetcher struct {
	files map[string]string
	links map[string]string
	err   error
	calls int
}

func (f *fakeFetcher) Fetch(_ context.Context, _ allow.Repo, _ string, dst string, _ io.Writer) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return "", err
	}
	for p, body := range f.files {
		full := filepath.Join(dst, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			return "", err
		}
	}
	for p, target := range f.links {
		full := filepath.Join(dst, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			return "", err
		}
		if err := os.Symlink(target, full); err != nil {
			return "", err
		}
	}
	return commit, nil
}

type fakeAllow struct {
	ok  bool
	err error
}

func (a fakeAllow) Allowed(allow.Repo) (bool, error) { return a.ok, a.err }

func planner(t *testing.T, a Allowlist, f Fetcher) (*Planner, string) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "work")
	return New(Config{WorkDir: work}, a, f), work
}

func codes(ps []deployapi.Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Code)
	}
	return out
}

func TestPlanRefusesBadInput(t *testing.T) {
	tests := []deployapi.PlanRequest{
		{Repo: "file:///tmp/x", Ref: "main"},
		{Repo: "github.com/example/hello", Ref: "--upload-pack=x"},
		{Repo: "github.com/example/hello", Ref: "main", Path: "../etc"},
		{Repo: "github.com/example/hello", Ref: "main", Path: "/abs"},
		{Repo: "github.com/example/hello", Ref: "main", Path: "a//b"},
		{Repo: "github.com/example/hello", Ref: "main", Path: "a/./b"},
		{Repo: "github.com/example/hello", Ref: "main", Path: "app"},
		{Repo: "github.com/example/hello", Ref: ""},
	}
	for _, req := range tests {
		t.Run(fmt.Sprintf("%+v", req), func(t *testing.T) {
			f := &fakeFetcher{}
			p, _ := planner(t, fakeAllow{ok: true}, f)
			_, err := p.Plan(t.Context(), req)
			require.ErrorIs(t, err, ErrInvalid)
			assert.Zero(t, f.calls)
		})
	}
}

func TestPlanNotAllowedNeverFetches(t *testing.T) {
	f := &fakeFetcher{}
	p, _ := planner(t, fakeAllow{ok: false}, f)
	resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/evil/x", Ref: "main"})
	require.NoError(t, err)
	assert.False(t, resp.Allowed)
	assert.Equal(t, []string{"repo.not_allowed"}, codes(resp.Problems))
	assert.Zero(t, f.calls)

	p, _ = planner(t, fakeAllow{err: errors.New("damaged allowlist")}, f)
	_, err = p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/evil/x", Ref: "main"})
	require.Error(t, err)
	assert.Zero(t, f.calls)
}

func TestPlanFetchFailures(t *testing.T) {
	tests := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: nope", source.ErrNoRef), "source.ref"},
		{fmt.Errorf("%w: 300 MB", source.ErrTooLarge), "source.too_large"},
		{errors.New("git clone: exit status 128: repository not found"), "source.fetch"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			p, _ := planner(t, fakeAllow{ok: true}, &fakeFetcher{err: tt.err})
			resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main"})
			require.NoError(t, err)
			assert.True(t, resp.Allowed)
			assert.Empty(t, resp.Commit)
			assert.Equal(t, []string{tt.code}, codes(resp.Problems))
		})
	}
}

func TestPlanGoodModule(t *testing.T) {
	f := &fakeFetcher{files: map[string]string{
		contract.ManifestFile: manifest, "Dockerfile": dockerfile, "README.md": "x",
	}}
	p, work := planner(t, fakeAllow{ok: true}, f)
	resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "https://github.com/example/hello.git", Ref: "main"})
	require.NoError(t, err)
	assert.True(t, resp.Allowed)
	assert.Equal(t, commit, resp.Commit)
	assert.Equal(t, "hello", resp.Manifest.ID)
	assert.Empty(t, resp.Problems)
	assert.NotNil(t, resp.Problems, "an empty list, not null, on the wire")

	left, err := os.ReadDir(work)
	require.NoError(t, err)
	assert.Empty(t, left, "the checkout is removed")
}

// A plan reads the repo's root, and only the root. A request that names a directory is refused before
// anything is fetched; a repo whose module still sits in a directory has no manifest at its root.
func TestPlanReadsTheRoot(t *testing.T) {
	f := &fakeFetcher{files: map[string]string{
		"app/" + contract.ManifestFile: manifest, "app/Dockerfile": dockerfile,
	}}
	p, _ := planner(t, fakeAllow{ok: true}, f)
	_, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main", Path: "app"})
	require.ErrorIs(t, err, ErrInvalid)
	assert.Contains(t, err.Error(), `path "app": a module is built from its repo's root`)
	assert.Zero(t, f.calls)

	resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main"})
	require.NoError(t, err)
	assert.Equal(t, commit, resp.Commit)
	assert.Equal(t, []string{"manifest.missing"}, codes(resp.Problems))
	assert.True(t, HasFatal(resp.Problems))
}

// A release tag vX.Y.Z plans only a manifest of version X.Y.Z; the answer names the tag.
func TestPlanByReleaseTag(t *testing.T) {
	tests := []struct {
		name, ref, version string
		tag                string
		problems           []string
		message            string
	}{
		{"the tag matches", "v1.0.0", "1.0.0", "v1.0.0", nil, ""},
		{"the tag does not match", "v1.1.0", "1.0.0", "v1.1.0", []string{"release.version"},
			"tag v1.1.0 does not match the manifest version 1.0.0"},
		{"a version that is no semver", "v1.0.0", "1.0.0-hub", "v1.0.0", []string{"release.version"},
			"tag v1.0.0 does not match the manifest version 1.0.0-hub"},
		{"no version", "v1.0.0", "", "v1.0.0", []string{"release.version"},
			"tag v1.0.0 does not match the manifest version (none)"},
		{"a branch is not checked", "main", "1.0.0-hub", "", nil, ""},
		{"nor a tag that is no release", "v1", "1.0.0-hub", "", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := strings.Replace(manifest, `version: "1.0.0"`, fmt.Sprintf("version: %q", tt.version), 1)
			p, _ := planner(t, fakeAllow{ok: true}, &fakeFetcher{files: map[string]string{
				contract.ManifestFile: m, "Dockerfile": dockerfile,
			}})
			resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: tt.ref})
			require.NoError(t, err)
			assert.Equal(t, commit, resp.Commit)
			assert.Equal(t, tt.tag, resp.Tag)
			assert.Equal(t, tt.problems, codes(resp.Problems))
			if tt.message != "" {
				assert.Equal(t, tt.message, resp.Problems[0].Message)
				assert.True(t, HasFatal(resp.Problems))
			}
		})
	}

	// A manifest that cannot be read says so, without a second word about the version.
	p, _ := planner(t, fakeAllow{ok: true}, &fakeFetcher{files: map[string]string{"Dockerfile": dockerfile}})
	resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "v1.0.0"})
	require.NoError(t, err)
	assert.Equal(t, []string{"manifest.missing"}, codes(resp.Problems))
	p, _ = planner(t, fakeAllow{ok: true}, &fakeFetcher{files: map[string]string{
		contract.ManifestFile: "contract: [", "Dockerfile": dockerfile,
	}})
	resp, err = p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "v1.0.0"})
	require.NoError(t, err)
	assert.Equal(t, []string{"manifest.parse"}, codes(resp.Problems))
}

func TestInspect(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		links map[string]string
		path  string
		codes []string
	}{
		{"good", map[string]string{"hub-module.yaml": manifest, "Dockerfile": dockerfile}, nil, "", nil},
		{"path missing", map[string]string{"hub-module.yaml": manifest}, nil, "mod", []string{"source.path"}},
		{"path is a file", map[string]string{"mod": "x"}, nil, "mod", []string{"source.path"}},
		{"path is a symlink out of the repo", nil, map[string]string{"mod": "/etc"}, "mod", []string{"source.path"}},
		{"a path segment is a symlink", map[string]string{"real/x/hub-module.yaml": manifest, "real/x/Dockerfile": dockerfile},
			map[string]string{"mod": "real"}, "mod/x", []string{"source.path"}},
		{"no manifest", map[string]string{"Dockerfile": dockerfile}, nil, "", []string{"manifest.missing"}},
		{"symlinked manifest", map[string]string{"Dockerfile": dockerfile},
			map[string]string{"hub-module.yaml": "/etc/hosts"}, "", []string{"manifest.missing"}},
		{"huge manifest", map[string]string{"hub-module.yaml": manifest + "#" + strings.Repeat("x", contract.MaxManifestBytes), "Dockerfile": dockerfile},
			nil, "", []string{"manifest.missing"}},
		{"unknown field", map[string]string{"hub-module.yaml": manifest + "extra: 1\n", "Dockerfile": dockerfile},
			nil, "", []string{"manifest.parse"}},
		{"no Dockerfile", map[string]string{"hub-module.yaml": manifest}, nil, "", []string{"dockerfile.missing"}},
		{"symlinked Dockerfile", map[string]string{"hub-module.yaml": manifest},
			map[string]string{"Dockerfile": "/etc/hosts"}, "", []string{"dockerfile.missing"}},
		{"root user", map[string]string{"hub-module.yaml": manifest, "Dockerfile": "FROM alpine\nUSER root\nEXPOSE 8080\n"},
			nil, "", []string{"dockerfile.user"}},
		{"host network: the contract's problem only", map[string]string{"hub-module.yaml": manifest,
			"Dockerfile": "FROM alpine\nRUN --network=host true\nUSER 1000\nEXPOSE 8080\n"}, nil, "", []string{"dockerfile.run"}},
		// The contract refuses --device itself (BuildKit runs it), before the build checks.
		{"device: the contract restriction", map[string]string{"hub-module.yaml": manifest,
			"Dockerfile": "FROM alpine\nRUN --device=/dev/kvm true\nUSER 1000\nEXPOSE 8080\n"}, nil, "", []string{"dockerfile.run"}},
		// The contract joins continuation lines itself, so it catches this before the build checks run.
		{"host network split over lines", map[string]string{"hub-module.yaml": manifest,
			"Dockerfile": "FROM alpine\nRUN --network=\\\nhost true\nUSER 1000\nEXPOSE 8080\n"}, nil, "", []string{"dockerfile.run"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "src")
			_, err := (&fakeFetcher{files: tt.files, links: tt.links}).Fetch(t.Context(), allow.Repo{}, "main", root, nil)
			require.NoError(t, err)
			_, ps := Inspect(root, tt.path)
			assert.Equal(t, tt.codes, codes(ps), "%v", ps)
			for _, p := range ps {
				assert.True(t, p.Fatal)
			}
		})
	}
}

// iconPNG is a valid side×side icon.
func iconPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetNRGBA(x, y, color.NRGBA{R: 0x30, G: 0xd1, B: 0x58, A: 0xff})
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

// An icon.png next to the manifest travels in the manifest; a bad one is a warning and is dropped, never a fatal
// problem. A module recorded with a directory reads the icon from that directory, as its manifest.
func TestInspectIcon(t *testing.T) {
	good := string(iconPNG(t, 256))
	base := map[string]string{"hub-module.yaml": manifest, "Dockerfile": dockerfile}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	tests := []struct {
		name    string
		files   map[string]string
		links   map[string]string
		path    string
		icon    string
		problem string
	}{
		{"no icon", base, nil, "", "", ""},
		{"a valid icon", with(map[string]string{"icon.png": good}), nil, "", good, ""},
		{"not a PNG", with(map[string]string{"icon.png": "not a png"}), nil, "", "", "not a PNG"},
		{"truncated", with(map[string]string{"icon.png": string(iconPNG(t, 256)[:60])}), nil, "", "", "does not decode"},
		{"too small", with(map[string]string{"icon.png": string(iconPNG(t, 32))}), nil, "", "", "outside 64 to 512"},
		{"too many bytes", with(map[string]string{"icon.png": strings.Repeat("x", contract.MaxIconBytes+1)}), nil, "", "",
			"larger than 128 KiB"},
		{"a symlink", base, map[string]string{"icon.png": "/etc/hosts"}, "", "", "not a regular file"},
		{"a directory", with(map[string]string{"icon.png/x": "x"}), nil, "", "", "not a regular file"},
		{"a recorded directory: the icon next to its manifest", map[string]string{"app/hub-module.yaml": manifest,
			"app/Dockerfile": dockerfile, "app/icon.png": good, "icon.png": "the root's is not read"}, nil, "app", good, ""},
		{"a recorded directory: none at the root is read", map[string]string{"app/hub-module.yaml": manifest,
			"app/Dockerfile": dockerfile, "icon.png": good}, nil, "app", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "src")
			_, err := (&fakeFetcher{files: tt.files, links: tt.links}).Fetch(t.Context(), allow.Repo{}, "main", root, nil)
			require.NoError(t, err)
			m, ps := Inspect(root, tt.path)
			assert.Equal(t, "hello", m.ID)
			if tt.icon == "" {
				assert.Nil(t, m.Icon)
			} else {
				assert.Equal(t, []byte(tt.icon), m.Icon)
			}
			assert.False(t, HasFatal(ps))
			if tt.problem == "" {
				assert.Empty(t, ps)
				return
			}
			require.Len(t, ps, 1)
			assert.Equal(t, "icon.invalid", ps[0].Code)
			assert.Contains(t, ps[0].Message, tt.problem)
			assert.Contains(t, ps[0].Message, "deployed without its icon")
		})
	}
}

func TestInspectContractProblems(t *testing.T) {
	root := filepath.Join(t.TempDir(), "src")
	bad := strings.Replace(manifest, "id: hello", "id: Hello_World", 1)
	_, err := (&fakeFetcher{files: map[string]string{"hub-module.yaml": bad, "Dockerfile": dockerfile}}).
		Fetch(t.Context(), allow.Repo{}, "main", root, nil)
	require.NoError(t, err)
	m, ps := Inspect(root, "")
	assert.Equal(t, "Hello_World", m.ID)
	require.NotEmpty(t, ps)
	assert.True(t, HasFatal(ps))
	assert.NotContains(t, codes(ps), "manifest.unsafe", "the backstop does not repeat the contract")
}

// A manifest with namespace, a field the contract retired, is refused for a new version (a plan, a deploy) with what
// to do, and read without the field for a version the deployer recorded before (InspectRecorded, the rebuild of its
// image).
func TestInspectRetiredNamespace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "src")
	_, err := (&fakeFetcher{files: map[string]string{"hub-module.yaml": manifest + "namespace: notes\n",
		"Dockerfile": dockerfile}}).Fetch(t.Context(), allow.Repo{}, "main", root, nil)
	require.NoError(t, err)
	m, ps := Inspect(root, "")
	require.Len(t, ps, 1)
	assert.Equal(t, "manifest.parse", ps[0].Code)
	assert.True(t, ps[0].Fatal)
	assert.Contains(t, ps[0].Message, "namespace is no longer a field of the contract; remove it")
	assert.Equal(t, "hello", m.ID, "the plan still shows the module")

	m, ps = InspectRecorded(root, "")
	assert.Empty(t, ps)
	want, err := contract.Parse([]byte(manifest))
	require.NoError(t, err)
	assert.Equal(t, want, m)
}

func TestInspectCacheMountWarns(t *testing.T) {
	root := filepath.Join(t.TempDir(), "src")
	df := "FROM golang\nRUN --mount=type=cache,target=/root/.cache true\nUSER 1000\nEXPOSE 8080\n"
	_, err := (&fakeFetcher{files: map[string]string{"hub-module.yaml": manifest, "Dockerfile": df}}).
		Fetch(t.Context(), allow.Repo{}, "main", root, nil)
	require.NoError(t, err)
	_, ps := Inspect(root, "")
	require.Len(t, ps, 1)
	assert.Equal(t, "build.cache", ps[0].Code)
	assert.False(t, HasFatal(ps))
}

func TestBackstop(t *testing.T) {
	good, err := contract.Parse([]byte(manifest))
	require.NoError(t, err)
	assert.Empty(t, backstop(good))

	tests := map[string]func(m *contract.Manifest){
		"id":        func(m *contract.Manifest) { m.ID = "../x" },
		"id -db":    func(m *contract.Manifest) { m.ID = "hello-db" }, // module hello's database network
		"http.port": func(m *contract.Manifest) { m.HTTP.Port = 80 },
		"processes": func(m *contract.Manifest) { m.Processes = map[string]contract.Process{"a/b": {Command: []string{"x"}}} },
		"secrets":   func(m *contract.Manifest) { m.Secrets = []string{"HUB_KEK"} },
	}
	for field, edit := range tests {
		t.Run(field, func(t *testing.T) {
			m := good
			edit(&m)
			ps := backstop(m)
			require.Len(t, ps, 1)
			assert.Equal(t, "manifest.unsafe", ps[0].Code)
			assert.Contains(t, ps[0].Message, strings.Fields(field)[0])
		})
	}
}

// gatedFetcher blocks every fetch until release is closed, telling entered when one starts.
type gatedFetcher struct {
	fakeFetcher
	mu      sync.Mutex // the fake's counter is not safe for concurrent use
	entered chan struct{}
	release chan struct{}
}

func (g *gatedFetcher) Fetch(ctx context.Context, r allow.Repo, ref, dst string, log io.Writer) (string, error) {
	g.entered <- struct{}{}
	<-g.release
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.fakeFetcher.Fetch(ctx, r, ref, dst, log)
}

// At most MaxPlans plans at once; one more is a conflict at once, and a slot frees when a plan ends.
func TestPlanLimit(t *testing.T) {
	g := &gatedFetcher{fakeFetcher: fakeFetcher{files: map[string]string{
		contract.ManifestFile: manifest, contract.DockerfileName: dockerfile,
	}}, entered: make(chan struct{}, MaxPlans), release: make(chan struct{})}
	p, _ := planner(t, fakeAllow{ok: true}, g)
	req := deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main"}

	errs := make(chan error, MaxPlans)
	for range MaxPlans {
		go func() {
			_, err := p.Plan(t.Context(), req)
			errs <- err
		}()
	}
	for range MaxPlans {
		<-g.entered
	}
	_, err := p.Plan(t.Context(), req)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "plans are running")

	resp, err := p.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main", Path: "../x"})
	require.ErrorIs(t, err, ErrInvalid, "bad input is still refused first")
	assert.Empty(t, resp.Commit)

	close(g.release)
	for range MaxPlans {
		require.NoError(t, <-errs)
	}
	resp, err = p.Plan(t.Context(), req)
	require.NoError(t, err, "the slots are free again")
	assert.Equal(t, commit, resp.Commit)
}
