package source

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/devXpro/family-hub/internal/deployer/allow"
)

// A release of a module is an annotated tag vMAJOR.MINOR.PATCH on an allowed ref, equal to the manifest's version
// (docs/CONTRACT.md, "Releases"). Only that strict form counts: v1.2, v1.2.3-rc1, 1.2.3 or v01.2.3 are no
// releases and are ignored.

// maxReleaseTags bounds how many release tags Releases looks at, the highest versions first.
const maxReleaseTags = 100

var reVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Version is a strict semantic version MAJOR.MINOR.PATCH: no prerelease, no build metadata, no leading zeros.
type Version struct {
	Major, Minor, Patch uint64
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Compare returns -1, 0 or +1 as v is below, equal to or above w.
func (v Version) Compare(w Version) int {
	return cmp.Or(cmp.Compare(v.Major, w.Major), cmp.Compare(v.Minor, w.Minor), cmp.Compare(v.Patch, w.Patch))
}

// ParseVersion parses a strict MAJOR.MINOR.PATCH, e.g. a manifest's "1.1.0"; "1.0.0-hub", "1.1", "01.1.0" and
// "v1.1.0" are not one.
func ParseVersion(s string) (Version, bool) {
	m := reVersion.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var parts [3]uint64
	for i := range parts {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return Version{}, false // too large
		}
		parts[i] = n
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, true
}

// ReleaseTag parses a release tag, "v" and a strict version (e.g. "v1.1.0"), and returns the version.
func ReleaseTag(ref string) (Version, bool) {
	s, ok := strings.CutPrefix(ref, "v")
	if !ok {
		return Version{}, false
	}
	return ParseVersion(s)
}

// Release is a release tag of a repo, peeled to its commit.
type Release struct {
	Tag     string // "v1.1.0"
	Version Version
	Commit  string // through every annotated tag down to the commit
}

// Releases is what a repo offers to deploy through the refs the allowlist grants it.
type Releases struct {
	// Tags are the release tags whose commits an allowed ref reaches, the rule of Fetch, the highest version first.
	Tags []Release
	// Branch is the first allowed ref, in the allowlist's order, that is a branch of the repo (the remote's default
	// branch for an entry without refs), and Head is the commit it points at. Both are empty when no allowed ref is a
	// branch.
	Branch, Head string
}

// Releases clones repo into dst, which must not exist yet, without a checkout, and returns its releases: the release
// tags that an allowed ref reaches, and the head of its first allowed branch for a repo without releases. A repo the
// allowlist does not grant is an ErrNoRef, as for Fetch. Git's output, without secrets, goes to log.
func (f *Fetcher) Releases(ctx context.Context, repo allow.Repo, dst string, log io.Writer) (Releases, error) {
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return Releases{}, fmt.Errorf("releases: %s already exists", dst)
	}
	refs, err := f.grants(repo)
	if err != nil {
		return Releases{}, err
	}
	ctx, g, done, err := f.session(ctx, repo, dst, log)
	if err != nil {
		return Releases{}, err
	}
	defer done()

	url := f.remote(repo)
	if _, err := g.run(ctx, "", "clone", "--filter=blob:none", "--no-checkout", "--quiet", "--", url, dst); err != nil {
		return Releases{}, err
	}
	_, tips, err := f.allowedTips(ctx, g, dst, refs)
	if err != nil {
		return Releases{}, err
	}
	var out Releases
	out.Branch, out.Head = f.firstBranch(ctx, g, dst, refs)

	names, err := g.run(ctx, dst, "for-each-ref", "--format=%(refname:strip=2)", "refs/tags/")
	if err != nil {
		return Releases{}, err
	}
	var tags []Release
	for _, name := range strings.Split(names, "\n") {
		if v, ok := ReleaseTag(name); ok {
			tags = append(tags, Release{Tag: name, Version: v})
		}
	}
	slices.SortFunc(tags, func(a, b Release) int { return b.Version.Compare(a.Version) })
	if len(tags) > maxReleaseTags {
		_, _ = fmt.Fprintf(g.log, "%d release tags; only the %d highest are looked at\n", len(tags), maxReleaseTags)
		tags = tags[:maxReleaseTags]
	}
	for _, t := range tags {
		commit, ok := g.commitOf(ctx, dst, "refs/tags/"+t.Tag)
		if !ok {
			if g.tooBig() {
				return Releases{}, fmt.Errorf("%w: over the cap while reading the tags", ErrTooLarge)
			}
			continue // a tag of a tree or a blob
		}
		if g.reaches(ctx, dst, commit, tips) {
			t.Commit = commit
			out.Tags = append(out.Tags, t)
		}
	}
	return out, nil
}

// firstBranch returns the first of refs that is a branch of the clone at dir, and its commit.
func (f *Fetcher) firstBranch(ctx context.Context, g *gitRun, dir string, refs []string) (string, string) {
	for _, ref := range refs {
		name := ref
		if ref == allow.DefaultBranch {
			out, err := g.run(ctx, dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
			n, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/origin/")
			if err != nil || !ok {
				continue
			}
			name = n
		}
		if commit, ok := g.commitOf(ctx, dir, "refs/remotes/origin/"+name); ok {
			return name, commit
		}
	}
	return "", ""
}
