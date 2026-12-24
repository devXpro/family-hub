package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/pkg/contract"
)

// stateVersion is written; version 1 (no tombstones) is still read.
const (
	stateVersion   = 2
	stateVersionV1 = 1
)

var (
	reModule = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	reJob    = regexp.MustCompile(`^job_[a-z2-7]{16}$`)
)

// version is one deployed version of a module.
type version struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
	// Tag is the release tag the version was deployed by; empty for a branch or a commit. Left out of the
	// file when empty, so a state without tagged deploys reads in an earlier deployer.
	Tag        string            `json:"tag,omitempty"`
	Manifest   contract.Manifest `json:"manifest"`
	DeployedAt time.Time         `json:"deployed_at"`
}

// UnmarshalJSON reads a version as strictly as loadState reads the rest of state.json, but for the manifest fields
// that the contract retired after the version was recorded (namespace): they are dropped, so the deployer still
// starts, runs and rolls back such a version, and its next save leaves them out.
func (v *version) UnmarshalJSON(data []byte) error {
	type plain version // without this method
	var in struct {
		plain
		Manifest struct {
			contract.Manifest
			Namespace json.RawMessage `json:"namespace"` // retired: the bundle names a module's tools by its id
		} `json:"manifest"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	*v = version(in.plain)
	v.Manifest = in.Manifest.Manifest
	return nil
}

// record is the deployer's record of one module in state.json.
type record struct {
	ID       string           `json:"id"`
	Desired  core.ModuleState `json:"desired"` // ModuleRunning or ModuleStopped: what the deployer restores on start
	State    core.ModuleState `json:"state"`
	Since    time.Time        `json:"since"`
	Current  version          `json:"current"`
	Previous *version         `json:"previous,omitempty"`
}

func (r *record) spec() Spec { return specOf(r.ID, r.Current) }

func specOf(id string, v version) Spec {
	return Spec{ID: id, Repo: v.Repo, Path: v.Path, Commit: v.Commit, Image: build.Tag(id, v.Commit), Manifest: v.Manifest}
}

func (r *record) info() deployapi.ModuleInfo {
	info := deployapi.ModuleInfo{
		ID:       r.ID,
		Repo:     r.Current.Repo,
		Path:     r.Current.Path,
		Commit:   r.Current.Commit,
		Tag:      r.Current.Tag,
		State:    string(r.State),
		Upstream: r.spec().Upstream(),
		Manifest: r.Current.Manifest,
		Since:    r.Since,
	}
	if r.Previous != nil {
		info.PrevCommit = r.Previous.Commit
	}
	return info
}

// tombstone is what the deployer remembers of a module removed with its data kept: the repo the id is bound to (a
// later deploy of the id must come from it), and the path and the last commit that ran.
type tombstone struct {
	Repo      string    `json:"repo"`
	Path      string    `json:"path"`
	Commit    string    `json:"commit"`
	RemovedAt time.Time `json:"removed_at"`
}

// state is the content of state.json.
type state struct {
	Version int                   `json:"version"`
	Modules map[string]*record    `json:"modules"`
	Kept    map[string]*tombstone `json:"kept,omitempty"` // by module id; never an id of Modules
}

func newState() *state {
	return &state{Version: stateVersion, Modules: map[string]*record{}, Kept: map[string]*tombstone{}}
}

// binding returns the repo module id is bound to: that of its record, or of its tombstone.
func (s *state) binding(id string) (repo string, ok bool) {
	if rec := s.Modules[id]; rec != nil {
		return rec.Current.Repo, true
	}
	if t := s.Kept[id]; t != nil {
		return t.Repo, true
	}
	return "", false
}

// loadState reads state.json. A missing file is an empty state; a damaged one is an error, so the deployer stops
// instead of forgetting its modules.
func loadState(path string) (*state, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the deployer's own state file
	if errors.Is(err, fs.ErrNotExist) {
		return newState(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	var s state
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("state %s: %w", path, err)
	}
	switch {
	case s.Version == stateVersionV1 && s.Kept != nil:
		return nil, fmt.Errorf("state %s: version 1 has no kept modules", path)
	case s.Version != stateVersion && s.Version != stateVersionV1:
		return nil, fmt.Errorf("state %s: version %d, want %d", path, s.Version, stateVersion)
	}
	s.Version = stateVersion // the next save writes the new version
	if s.Modules == nil {
		s.Modules = map[string]*record{}
	}
	if s.Kept == nil {
		s.Kept = map[string]*tombstone{}
	}
	for id, r := range s.Modules {
		if r == nil || r.ID != id || !reModule.MatchString(id) || r.Current.Commit == "" {
			return nil, fmt.Errorf("state %s: damaged record %q", path, id)
		}
	}
	for id, t := range s.Kept {
		if t == nil || !reModule.MatchString(id) || t.Repo == "" || s.Modules[id] != nil {
			return nil, fmt.Errorf("state %s: damaged kept module %q", path, id)
		}
	}
	return &s, nil
}

func (s *state) save(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

// writeAtomic replaces path with data (mode 0600) so a reader never sees half of it.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// checkBinding refuses a version of module id from another repo than the one the id is bound to. Moving
// an id to another repo means removing it with its data first.
//
// The path is not bound: every new deploy builds the repo's root, so a module deployed from a directory of
// the same repo before moves to the root with its next deploy, and a rollback may swap a version of that directory
// back in. A deploy never names a path any more (check.RootOnly), so only the root and the recorded versions'
// directories of the bound repo can ever run under the id.
func (s *state) checkBinding(id, repo string) error {
	bRepo, ok := s.binding(id)
	if !ok || bRepo == repo {
		return nil
	}
	return fmt.Errorf("%w: %s is bound to %s; to move it to another repo, remove it with its data first",
		core.ErrConflict, id, bRepo)
}

// checkInstalled refuses a deploy of the version module id runs: the same commit from the same directory
// has nothing new, and rebuilding it only interrupts the families. A module recorded from a directory of its repo
// may move to the root at the same commit. Starting a module, its secrets and the rebuild of a missing
// image are not deploys and stay as they were.
func (s *state) checkInstalled(id, commit, path string) error {
	rec := s.Modules[id]
	if rec == nil || rec.Current.Commit != commit || rec.Current.Path != path {
		return nil
	}
	return fmt.Errorf("%w: already installed: %s runs commit %.12s", core.ErrConflict, id, commit)
}
