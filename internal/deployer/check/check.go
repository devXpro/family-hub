// Package check is the deployer's plan: resolve a ref to a commit, read the module's manifest,
// and run the contract's checks and the build restrictions, without building anything. Deploy jobs run the same
// Inspect on their own checkout.
package check

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/source"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ErrInvalid marks a request the deployer refuses to look at; the API answers 400.
var ErrInvalid = errors.New("invalid")

const (
	// maxDockerfileBytes caps the Dockerfile read here; the build reads it again with the same cap.
	maxDockerfileBytes = 1 << 20
	// MaxPlans is how many plans run at once; each is a clone of up to 200 MB. One more is refused.
	MaxPlans = 2
)

var (
	rePathSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	// The deployer's own uses of manifest values: ids and process names name containers, networks and
	// directories, and secret names name files. contract.Validate checks the same; this is the backstop.
	reID      = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	reProcess = regexp.MustCompile(`^[a-z][a-z0-9-]{0,20}$`)
	reSecret  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

// Allowlist says whether a repo may be fetched.
type Allowlist interface {
	Allowed(repo allow.Repo) (bool, error)
}

// Fetcher checks a repo out; *source.Fetcher is one.
type Fetcher interface {
	Fetch(ctx context.Context, repo allow.Repo, ref, dst string, log io.Writer) (string, error)
}

// Config of the planner.
type Config struct {
	WorkDir string // data/deployer/work: checkouts live here while a plan runs
}

// Planner runs plans.
type Planner struct {
	allow Allowlist
	fetch Fetcher
	work  string
	slots chan struct{} // one per running plan
}

// New returns a Planner.
func New(cfg Config, a Allowlist, f Fetcher) *Planner {
	return &Planner{allow: a, fetch: f, work: cfg.WorkDir, slots: make(chan struct{}, MaxPlans)}
}

// Module provides *Planner.
var Module = fx.Module("check", fx.Provide(func(cfg Config, a *allow.File, f *source.Fetcher) *Planner {
	return New(cfg, a, f)
}))

// RootOnly refuses a module path in a new plan or deploy: a module's hub-module.yaml and Dockerfile are
// at its repo's root (docs/CONTRACT.md). A module deployed from a directory before keeps that directory for the
// versions it recorded: a start, the rebuild of a missing image and a rollback read the path of the version they
// run (ModuleDir, Inspect).
func RootOnly(path string) error {
	if path != "" {
		return fmt.Errorf("%w: path %q: a module is built from its repo's root, where hub-module.yaml and the "+
			"Dockerfile are; leave path empty", ErrInvalid, path)
	}
	return nil
}

// ValidPath checks the module's directory inside its repo: "" for the root, or a relative path of plain segments.
// Only recorded versions have a directory (RootOnly).
func ValidPath(p string) error {
	if p == "" {
		return nil
	}
	if len(p) > 200 {
		return fmt.Errorf("%w: path is too long", ErrInvalid)
	}
	for _, seg := range strings.Split(p, "/") {
		if !rePathSegment.MatchString(seg) {
			return fmt.Errorf("%w: path %q: want a relative path of plain directory names", ErrInvalid, p)
		}
	}
	return nil
}

// Plan resolves req.Ref and checks the module at the repo's root; a request with a path is refused (RootOnly). Bad
// input is an ErrInvalid error; everything found in the repo, including a failed fetch, comes back as problems. A
// repo outside the allowlist is never fetched. While MaxPlans plans run, another one is a core.ErrConflict error at
// once (409); it never waits.
func (p *Planner) Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	repo, err := allow.ParseRepo(req.Repo)
	if err != nil {
		return deployapi.PlanResponse{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := source.ValidRef(req.Ref); err != nil {
		return deployapi.PlanResponse{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := RootOnly(req.Path); err != nil {
		return deployapi.PlanResponse{}, err
	}
	allowed, err := p.allow.Allowed(repo)
	if err != nil {
		return deployapi.PlanResponse{}, err
	}
	resp := deployapi.PlanResponse{Allowed: allowed, Problems: []deployapi.Problem{}}
	if !allowed {
		resp.Problems = append(resp.Problems, NotAllowed(repo))
		return resp, nil
	}

	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		return deployapi.PlanResponse{}, fmt.Errorf("%w: %d plans are running already; try again when one has finished",
			core.ErrConflict, MaxPlans)
	}
	if err := os.MkdirAll(p.work, 0o700); err != nil {
		return deployapi.PlanResponse{}, fmt.Errorf("plan: %w", err)
	}
	dir, err := os.MkdirTemp(p.work, "plan-")
	if err != nil {
		return deployapi.PlanResponse{}, fmt.Errorf("plan: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	src := filepath.Join(dir, "src")
	commit, err := p.fetch.Fetch(ctx, repo, req.Ref, src, io.Discard)
	if err != nil {
		resp.Problems = append(resp.Problems, FetchProblem(err))
		return resp, nil
	}
	resp.Commit = commit
	m, problems := Inspect(src, "")
	if _, ok := source.ReleaseTag(req.Ref); ok {
		resp.Tag = req.Ref
		problems = ReleaseVersion(req.Ref, m, problems)
	}
	resp.Manifest = m
	resp.Problems = append(resp.Problems, problems...)
	return resp, nil
}

// ReleaseVersion checks a release tag against the manifest at its commit: a ref vX.Y.Z is deployed only
// when the manifest's version is X.Y.Z. It returns ps with the refusal added, or unchanged for a ref that is no
// release tag, a match, or a manifest that could not be read (ps says why already).
func ReleaseVersion(ref string, m contract.Manifest, ps []deployapi.Problem) []deployapi.Problem {
	v, ok := source.ReleaseTag(ref)
	if !ok || m.Version == v.String() {
		return ps
	}
	for _, p := range ps {
		if p.Code == "source.path" || p.Code == "manifest.missing" || p.Code == "manifest.parse" {
			return ps
		}
	}
	version := m.Version
	if version == "" {
		version = "(none)"
	}
	return append(ps, deployapi.Problem{Code: "release.version", Fatal: true,
		Message: fmt.Sprintf("tag %s does not match the manifest version %s", ref, version)})
}

// NotAllowed is the problem of a repo outside the allowlist.
func NotAllowed(repo allow.Repo) deployapi.Problem {
	return deployapi.Problem{Code: "repo.not_allowed", Fatal: true,
		Message: fmt.Sprintf("%s does not match the deployer's allowlist; add it on the server with `deployer allow add`", repo)}
}

// FetchProblem turns a fetch error into a problem.
func FetchProblem(err error) deployapi.Problem {
	code := "source.fetch"
	switch {
	case errors.Is(err, source.ErrNoRef), errors.Is(err, source.ErrBadRef):
		code = "source.ref"
	case errors.Is(err, source.ErrTooLarge):
		code = "source.too_large"
	}
	return deployapi.Problem{Code: code, Message: err.Error(), Fatal: true}
}

// Inspect checks the module at path inside the checkout root: the path itself, the manifest (contract.Parse,
// contract.Validate) and the Dockerfile (contract.ValidateDockerfile, then the build restrictions). It returns the
// manifest as far as it could be read.
func Inspect(root, path string) (contract.Manifest, []deployapi.Problem) {
	return inspect(root, path, contract.Parse)
}

// InspectRecorded is Inspect for a version the deployer recorded, whose missing image it rebuilds: the manifest is
// read with contract.ParseRecorded, so a field the contract retired after that version was deployed does not keep
// it from starting or from a rollback. A new version is checked with Inspect.
func InspectRecorded(root, path string) (contract.Manifest, []deployapi.Problem) {
	return inspect(root, path, contract.ParseRecorded)
}

func inspect(root, path string, parse func([]byte) (contract.Manifest, error)) (contract.Manifest,
	[]deployapi.Problem) {
	var m contract.Manifest
	dir, err := ModuleDir(root, path)
	if err != nil {
		return m, []deployapi.Problem{{Code: "source.path", Message: err.Error(), Fatal: true}}
	}

	data, err := readRegular(filepath.Join(dir, contract.ManifestFile), contract.MaxManifestBytes)
	if err != nil {
		return m, []deployapi.Problem{{Code: "manifest.missing", Message: err.Error(), Fatal: true}}
	}
	m, err = parse(data)
	if err != nil {
		return m, []deployapi.Problem{{Code: "manifest.parse", Message: err.Error(), Fatal: true}}
	}
	problems := fromContract(contract.Validate(m))
	if !HasFatal(problems) {
		problems = append(problems, backstop(m)...)
	}
	icon, iconProblem := readIcon(dir)
	m.Icon = icon

	dockerfile, err := readRegular(filepath.Join(dir, contract.DockerfileName), maxDockerfileBytes)
	if err != nil {
		return m, append(problems, deployapi.Problem{Code: "dockerfile.missing", Message: err.Error(), Fatal: true})
	}
	dps := fromContract(contract.ValidateDockerfile(dockerfile, m))
	if !HasFatal(dps) {
		dps = append(dps, build.CheckDockerfile(dockerfile)...)
	}
	problems = append(problems, dps...)
	if iconProblem != nil {
		problems = append(problems, *iconProblem)
	}
	return m, problems
}

// readIcon reads the module's optional icon.png from dir, the directory of its manifest. No file is no icon and no
// problem; a file that is no regular file, too large or no valid icon (contract.ValidateIcon) is dropped with a
// warning: a bad icon never stops a deploy, the module only shows the hub's own tile.
func readIcon(dir string) ([]byte, *deployapi.Problem) {
	path := filepath.Join(dir, contract.IconFile)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	data, err := readRegular(path, contract.MaxIconBytes)
	if err == nil {
		err = contract.ValidateIcon(data)
	}
	if err != nil {
		return nil, &deployapi.Problem{Code: "icon.invalid", Fatal: false,
			Message: err.Error() + "; the module is deployed without its icon"}
	}
	return data, nil
}

// ModuleDir returns root/path after checking that every segment of path is a real directory, not a symlink, so
// the build context and the files the deployer reads stay inside the checkout.
func ModuleDir(root, path string) (string, error) {
	if err := ValidPath(path); err != nil {
		return "", err
	}
	dir := root
	if path == "" {
		return dir, nil
	}
	for _, seg := range strings.Split(path, "/") {
		dir = filepath.Join(dir, seg)
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			return "", fmt.Errorf("the module path %q is not a directory of the repo", path)
		}
	}
	return dir, nil
}

// readRegular reads a regular file of at most limit bytes; symlinks are refused.
func readRegular(path string, limit int64) ([]byte, error) {
	name := filepath.Base(path)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("%s is missing", name)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit>>10)
	}
	f, err := os.Open(path) //nolint:gosec // G304: a checked regular file inside the deployer's checkout
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", name, limit>>10)
	}
	return data, nil
}

func fromContract(ps []contract.Problem) []deployapi.Problem {
	out := make([]deployapi.Problem, 0, len(ps))
	for _, p := range ps {
		msg := p.Message
		if p.Field != "" {
			msg = p.Field + ": " + msg
		}
		out = append(out, deployapi.Problem{Code: p.Code, Message: msg, Fatal: true})
	}
	return out
}

// backstop re-checks the manifest values the deployer turns into names and paths.
func backstop(m contract.Manifest) []deployapi.Problem {
	var bad []string
	// The suffix -db is reserved: fh-mod-<id>-db is the database network of module <id> (as contract.Validate).
	if !reID.MatchString(m.ID) || strings.HasSuffix(m.ID, "-db") {
		bad = append(bad, "id")
	}
	if m.HTTP.Port < 1024 || m.HTTP.Port > 65535 {
		bad = append(bad, "http.port")
	}
	for name := range m.Processes {
		if !reProcess.MatchString(name) {
			bad = append(bad, "processes")
			break
		}
	}
	for _, s := range m.Secrets {
		if !reSecret.MatchString(s) || s == contract.SecretKEK || s == contract.SecretDBURL {
			bad = append(bad, "secrets")
			break
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return []deployapi.Problem{{Code: "manifest.unsafe", Fatal: true,
		Message: "the deployer cannot use these manifest values: " + strings.Join(bad, ", ")}}
}

// HasFatal reports whether ps holds a fatal problem.
func HasFatal(ps []deployapi.Problem) bool {
	for _, p := range ps {
		if p.Fatal {
			return true
		}
	}
	return false
}
