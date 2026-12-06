// Package release tells whether a deployed module has an update: the highest release tag vX.Y.Z of its
// repo whose commit an allowed ref reaches, by the rule of deploys (internal/deployer/source), against the commit and
// the manifest version that run. A repo without release tags falls back to the head of its first allowed branch.
//
// The deployer holds the GitHub token and the allowlist, so it reads the repo; the hub only asks. What a read finds
// is kept per module for about a minute, failures too; a refresh reads again. A git, GitHub or allowlist failure is
// the state "unknown", never an error: the hub then offers a plain update, as before the card.
package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/source"
)

// Defaults of a Checker.
const (
	DefaultTTL     = time.Minute
	DefaultTimeout = 45 * time.Second
	// WorkPrefix names a check's directory in the work directory; the runner removes those of a crashed run.
	WorkPrefix = "release-"
	// minRefresh: a refresh this soon after the last read takes that read, so a tapped-twice «Проверить снова» does
	// not clone twice.
	minRefresh = 5 * time.Second
	// maxReads is how many repos are read at once; more wait.
	maxReads   = 2
	maxMessage = 300
)

// Lister reads the releases of a repo; *source.Fetcher is one.
type Lister interface {
	Releases(ctx context.Context, repo allow.Repo, dst string, log io.Writer) (source.Releases, error)
}

// Allowlist tells the refs a repo may deploy from; *allow.File is one. A change of them reads the repo again.
type Allowlist interface {
	Refs(repo allow.Repo) ([]string, error)
}

// Config of a Checker.
type Config struct {
	WorkDir string        // data/deployer/work: a read's clone lives there while it runs
	TTL     time.Duration // how long a read is kept; DefaultTTL when zero
	Timeout time.Duration // of one read; DefaultTimeout when zero
}

// Checker answers release checks. It is safe for concurrent use.
type Checker struct {
	cfg   Config
	list  Lister
	allow Allowlist
	log   *zap.Logger
	now   func() time.Time
	slots chan struct{}

	ctx    context.Context // reads run under it; Close cancels it
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	reads  map[string]*read // by module id
	closed bool
}

// read is one read of a module's repo: in flight until done is closed, then its result.
type read struct {
	key  string // repo@refs
	done chan struct{}
	at   time.Time
	rel  source.Releases
	err  error
}

// New returns a Checker. A nil logger discards; a nil clock is the system clock.
func New(cfg Config, l Lister, a Allowlist, log *zap.Logger, now func() time.Time) *Checker {
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if log == nil {
		log = zap.NewNop()
	}
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Checker{cfg: cfg, list: l, allow: a, log: log, now: func() time.Time { return now().UTC() },
		slots: make(chan struct{}, maxReads), ctx: ctx, cancel: cancel, reads: map[string]*read{}}
}

// Module provides *Checker and stops its reads with the app.
var Module = fx.Module("release", fx.Provide(func(cfg Config, f *source.Fetcher, a *allow.File, log *zap.Logger,
	lc fx.Lifecycle) *Checker {
	c := New(cfg, f, a, log.Named("release"), nil)
	lc.Append(fx.Hook{OnStop: func(context.Context) error {
		c.Close()
		return nil
	}})
	return c
}))

// Close cancels the reads in flight and waits for them; later checks answer unknown.
func (c *Checker) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

// Check answers whether module m has an update. refresh reads the repo again unless the last read is only seconds
// old. A failure is the state unknown with a Message; when ctx ends first, the read goes on for the next check.
func (c *Checker) Check(ctx context.Context, m deployapi.ModuleInfo, refresh bool) deployapi.Release {
	out := deployapi.Release{Module: m.ID,
		Installed: deployapi.ReleaseRef{Commit: m.Commit, Tag: m.Tag, Version: m.Manifest.Version}}
	repo, err := allow.ParseRepo(m.Repo)
	if err != nil {
		return unknown(out, err)
	}
	refs, err := c.allow.Refs(repo)
	if err != nil {
		return unknown(out, err)
	}
	if len(refs) == 0 {
		return unknown(out, fmt.Errorf("the allowlist does not grant %s any more", repo))
	}
	rd := c.start(m.ID, repo, refs, refresh)
	select {
	case <-rd.done:
	case <-ctx.Done():
		return unknown(out, ctx.Err())
	}
	out.CheckedAt = rd.at
	if rd.err != nil {
		return unknown(out, rd.err)
	}
	return decide(out, repo, rd.rel)
}

// start returns the read of module id that answers this check: the last one when it is for the same repo and refs and
// fresh enough, or in flight; otherwise a new one.
func (c *Checker) start(id string, repo allow.Repo, refs []string, refresh bool) *read {
	key := repo.String() + "@" + strings.Join(refs, ",")
	c.mu.Lock()
	defer c.mu.Unlock()
	if rd := c.reads[id]; rd != nil && rd.key == key {
		select {
		case <-rd.done:
			age := c.now().Sub(rd.at)
			if age < c.cfg.TTL && (!refresh || age < minRefresh) {
				return rd
			}
		default:
			return rd // in flight
		}
	}
	rd := &read{key: key, done: make(chan struct{})}
	if c.closed {
		rd.err, rd.at = errors.New("the deployer is stopping"), c.now()
		close(rd.done)
		return rd
	}
	c.reads[id] = rd
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		rd.rel, rd.err = c.fetch(id, repo)
		rd.at = c.now()
		close(rd.done)
	}()
	return rd
}

// fetch reads repo's releases in a fresh directory of the work directory, at most maxReads at once.
func (c *Checker) fetch(id string, repo allow.Repo) (source.Releases, error) {
	ctx, cancel := context.WithTimeout(c.ctx, c.cfg.Timeout)
	defer cancel()
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return source.Releases{}, fmt.Errorf("waiting for another release check: %w", ctx.Err())
	}
	if err := os.MkdirAll(c.cfg.WorkDir, 0o700); err != nil {
		return source.Releases{}, fmt.Errorf("release check: %w", err)
	}
	dir, err := os.MkdirTemp(c.cfg.WorkDir, WorkPrefix)
	if err != nil {
		return source.Releases{}, fmt.Errorf("release check: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	rel, err := c.list.Releases(ctx, repo, filepath.Join(dir, "src"), io.Discard)
	if err != nil {
		// The fetcher's errors hold no token: git's output is scrubbed, and the URL carries no credentials.
		c.log.Warn("a release check failed", zap.String("module", id), zap.String("repo", repo.String()),
			zap.Error(err))
	}
	return rel, err
}

// decide fills in the latest release and the state from what the repo offers.
func decide(out deployapi.Release, repo allow.Repo, rel source.Releases) deployapi.Release {
	if out.Installed.Tag == "" { // deployed by a branch or a commit: the highest release tag at that commit
		for _, t := range rel.Tags {
			if t.Commit == out.Installed.Commit {
				out.Installed.Tag = t.Tag
				break
			}
		}
	}
	if len(rel.Tags) == 0 {
		if rel.Head == "" {
			return unknown(out, errors.New("the repo has no release tags, and no allowed branch to compare with"))
		}
		out.State, out.Update = deployapi.ReleaseNoReleases, rel.Head != out.Installed.Commit
		out.Latest = &deployapi.ReleaseRef{Commit: rel.Head, Branch: rel.Branch}
		return out
	}
	latest := rel.Tags[0]
	out.Latest = &deployapi.ReleaseRef{Commit: latest.Commit, Tag: latest.Tag, Version: latest.Version.String(),
		URL: releaseURL(repo, latest.Tag)}
	out.Update = latest.Commit != out.Installed.Commit
	if v, ok := source.ParseVersion(out.Installed.Version); ok && out.Update {
		out.Update = latest.Version.Compare(v) > 0 // a lower release is never offered
	}
	out.State = deployapi.ReleaseLatest
	if out.Update {
		out.State = deployapi.ReleaseUpdate
	}
	return out
}

// releaseURL is the page of a release on GitHub; other hosts have none.
func releaseURL(repo allow.Repo, tag string) string {
	if repo.Host != "github.com" {
		return ""
	}
	return "https://github.com/" + repo.Owner + "/" + repo.Name + "/releases/tag/" + tag
}

func unknown(out deployapi.Release, err error) deployapi.Release {
	msg := err.Error()
	if len(msg) > maxMessage {
		msg = msg[:maxMessage] + "..."
	}
	out.State, out.Update, out.Latest, out.Message = deployapi.ReleaseUnknown, false, nil, msg
	return out
}
