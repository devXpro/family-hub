// Package allow keeps the deployer's repo allowlist, data/deployer/allowlist.yaml.
//
// An entry names a repo and the refs it may deploy from: "host/owner/name@ref,ref", e.g.
// "github.com/example/school-module@main,stable". Without "@…" the only ref is the remote's default branch. Only
// commits that an allowed ref reaches are deployed (internal/deployer/source), so a commit pushed to a fork or to an
// unlisted branch never is.
//
// Only `deployer allow add|remove|list`, run on the server, changes the file. The socket API only reads it, and it
// is read again on every check, so a change takes effect at once.
package allow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.uber.org/fx"
	"go.yaml.in/yaml/v3"
)

// FileName is the allowlist's name inside data/deployer.
const FileName = "allowlist.yaml"

// DefaultBranch is the ref of an entry without refs: the remote's default branch (refs/remotes/origin/HEAD of a
// fresh clone). It may also be listed explicitly, as "HEAD".
const DefaultBranch = "HEAD"

var (
	reHost    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	reSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	reGlob    = regexp.MustCompile(`^[A-Za-z0-9._*?-]{1,100}$`)
	reRef     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$`)
	reCommit  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Repo names a repository the way the deployer does: "host/owner/name", e.g. "github.com/example/notes".
type Repo struct {
	Host  string // lower case
	Owner string
	Name  string
}

func (r Repo) String() string { return r.Host + "/" + r.Owner + "/" + r.Name }

// ParseRepo parses s strictly. An "https://" prefix and a ".git" suffix are accepted and dropped; any other scheme,
// user info, port, query, fragment or extra path segment is refused.
func ParseRepo(s string) (Repo, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "https://")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return Repo{}, fmt.Errorf("repo %q: want host/owner/name", s)
	}
	r := Repo{Host: strings.ToLower(parts[0]), Owner: parts[1], Name: parts[2]}
	if !reHost.MatchString(r.Host) {
		return Repo{}, fmt.Errorf("repo %q: bad host", s)
	}
	if !reSegment.MatchString(r.Owner) || !reSegment.MatchString(r.Name) {
		return Repo{}, fmt.Errorf("repo %q: bad owner or name", s)
	}
	return r, nil
}

// ValidRefName checks a branch or tag name: plain characters, no "..", "//", a trailing "/" or "." or ".lock", and
// nothing git would read as a revision expression or an option.
func ValidRefName(ref string) error {
	if !reRef.MatchString(ref) || strings.Contains(ref, "..") || strings.Contains(ref, "//") ||
		strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("ref %q: want a branch or a tag name", ref)
	}
	return nil
}

// ValidatePattern checks the repo part of an entry: "host/owner/name", where host and owner are literal and name may
// use the wildcards * and ?, e.g. "github.com/example/notes".
func ValidatePattern(p string) error {
	parts := strings.Split(p, "/")
	if len(parts) != 3 {
		return fmt.Errorf("pattern %q: want host/owner/name, e.g. github.com/example/notes", p)
	}
	if !reHost.MatchString(strings.ToLower(parts[0])) {
		return fmt.Errorf("pattern %q: the host must be literal, e.g. github.com", p)
	}
	if !reSegment.MatchString(parts[1]) {
		return fmt.Errorf("pattern %q: the owner must be literal", p)
	}
	if !reGlob.MatchString(parts[2]) {
		return fmt.Errorf("pattern %q: the name may use only letters, digits, . _ - and the wildcards * ?", p)
	}
	return nil
}

// Entry is one line of the allowlist.
type Entry struct {
	Pattern string   // host/owner/name; the name may hold * and ?
	Refs    []string // branches or tags, in the order given; none means the default branch
}

// ParseEntry parses "host/owner/name[@ref[,ref…]]". Refs are case-sensitive, as git's are; duplicates are dropped.
//
// A name wildcard without refs parses, so that an old file stays readable and its entry can be removed, but it
// grants nothing (Grants) and Add refuses it.
func ParseEntry(s string) (Entry, error) {
	pattern, refs, hasRefs := strings.Cut(s, "@")
	if err := ValidatePattern(pattern); err != nil {
		return Entry{}, err
	}
	e := Entry{Pattern: pattern}
	if !hasRefs {
		return e, nil
	}
	if refs == "" {
		return Entry{}, fmt.Errorf("entry %q: no refs after @; want host/owner/name@ref,ref", s)
	}
	for _, ref := range strings.Split(refs, ",") {
		if err := ValidRefName(ref); err != nil {
			return Entry{}, fmt.Errorf("entry %q: %w", s, err)
		}
		if reCommit.MatchString(ref) {
			return Entry{}, fmt.Errorf("entry %q: %q is a commit; list branches or tags", s, ref)
		}
		if !slices.Contains(e.Refs, ref) {
			e.Refs = append(e.Refs, ref)
		}
	}
	return e, nil
}

// String is the entry as the file and `deployer allow list` hold it: "host/owner/name@ref,ref".
func (e Entry) String() string {
	if len(e.Refs) == 0 {
		return e.Pattern
	}
	return e.Pattern + "@" + strings.Join(e.Refs, ",")
}

// Wildcard reports whether the entry's name holds * or ?.
func (e Entry) Wildcard() bool { return strings.ContainsAny(e.Pattern, "*?") }

// Grants returns the refs the entry grants a repo it matches: its refs, DefaultBranch when it lists none, and
// nothing for a name wildcard without refs.
func (e Entry) Grants() []string {
	if len(e.Refs) > 0 {
		return slices.Clone(e.Refs)
	}
	if e.Wildcard() {
		return nil
	}
	return []string{DefaultBranch}
}

// Matches reports whether repo matches the entry's pattern, ignoring case as GitHub does for owners and names.
func (e Entry) Matches(repo Repo) bool {
	ok, err := path.Match(strings.ToLower(e.Pattern), strings.ToLower(repo.String()))
	return err == nil && ok
}

// Warnings are what `deployer allow list` should say about the entry; none for an exact repo with refs.
func (e Entry) Warnings() []string {
	var w []string
	switch {
	case e.Wildcard() && len(e.Refs) == 0:
		w = append(w, "grants nothing: a name wildcard needs explicit refs; remove it and add exact repos with refs")
	case e.Wildcard():
		w = append(w, "a name wildcard: every present and future repo it matches may deploy; prefer exact repos")
	case len(e.Refs) == 0:
		w = append(w, "no refs: only the default branch may deploy; prefer explicit refs such as @main")
	}
	return w
}

// Warnings returns the warnings of the entry s (see Entry.Warnings), or the reason it does not parse.
func Warnings(s string) []string {
	e, err := ParseEntry(s)
	if err != nil {
		return []string{err.Error()}
	}
	return e.Warnings()
}

// Grant returns the refs that entries grant repo, in file order without duplicates; none when no entry grants it.
// Entries that do not parse grant nothing.
func Grant(entries []string, repo Repo) []string {
	var refs []string
	for _, s := range entries {
		e, err := ParseEntry(s)
		if err != nil || !e.Matches(repo) {
			continue
		}
		for _, ref := range e.Grants() {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// Match reports whether entries grant repo at least one ref.
func Match(entries []string, repo Repo) bool { return len(Grant(entries, repo)) > 0 }

// Config says where the allowlist lives.
type Config struct {
	Path string // data/deployer/allowlist.yaml
}

// File is the allowlist file.
type File struct {
	path string
}

// New returns the allowlist at cfg.Path. The file need not exist: a missing file allows nothing.
func New(cfg Config) *File { return &File{path: cfg.Path} }

// Module provides *File.
var Module = fx.Module("allow", fx.Provide(New))

type document struct {
	Patterns []string `yaml:"patterns"`
}

const header = "# Repos the deployer may fetch, as host/owner/name@ref,ref; without @refs only the default branch.\n" +
	"# Only commits an allowed ref reaches are deployed. Change it only with `deployer allow add|remove|list`.\n"

// List returns the entries as "host/owner/name@ref,ref". A missing file is an empty list; a damaged one is an
// error, so checks fail closed.
func (f *File) List() ([]string, error) {
	entries, err := f.entries()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.String())
	}
	return out, nil
}

func (f *File) entries() ([]Entry, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("allowlist: %w", err)
	}
	var doc document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("allowlist %s: %w", f.path, err)
	}
	entries := make([]Entry, 0, len(doc.Patterns))
	for _, s := range doc.Patterns {
		e, err := ParseEntry(s)
		if err != nil {
			return nil, fmt.Errorf("allowlist %s: %w", f.path, err)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// Refs returns the refs the allowlist grants repo (see Grant); none when it is not allowed.
func (f *File) Refs(repo Repo) ([]string, error) {
	entries, err := f.List()
	if err != nil {
		return nil, err
	}
	return Grant(entries, repo), nil
}

// Allowed reports whether the allowlist grants repo at least one ref.
func (f *File) Allowed(repo Repo) (bool, error) {
	refs, err := f.Refs(repo)
	if err != nil {
		return false, err
	}
	return len(refs) > 0, nil
}

// Add appends the entry s. It reports false when the same repo pattern (ignoring case) is there with the same refs,
// and fails when it is there with other refs: remove it first to change them. A name wildcard needs refs.
func (f *File) Add(s string) (bool, error) {
	e, err := ParseEntry(s)
	if err != nil {
		return false, err
	}
	if e.Wildcard() && len(e.Refs) == 0 {
		return false, fmt.Errorf("entry %q: a name wildcard needs explicit refs (host/owner/name@ref,ref); "+
			"prefer exact repos", s)
	}
	entries, err := f.entries()
	if err != nil {
		return false, err
	}
	for _, old := range entries {
		if !strings.EqualFold(old.Pattern, e.Pattern) {
			continue
		}
		if sameRefs(old.Refs, e.Refs) {
			return false, nil
		}
		return false, fmt.Errorf("%s is already allowed as %s; remove it first to change its refs", e.Pattern, old)
	}
	return true, f.write(append(entries, e))
}

// Remove drops the entry of the repo pattern of s (ignoring case). When s names refs, they must be the entry's.
// It reports false when no such entry is there.
func (f *File) Remove(s string) (bool, error) {
	e, err := ParseEntry(s)
	if err != nil {
		return false, err
	}
	entries, err := f.entries()
	if err != nil {
		return false, err
	}
	kept := make([]Entry, 0, len(entries))
	for _, old := range entries {
		if strings.EqualFold(old.Pattern, e.Pattern) && (len(e.Refs) == 0 || sameRefs(old.Refs, e.Refs)) {
			continue
		}
		kept = append(kept, old)
	}
	if len(kept) == len(entries) {
		return false, nil
	}
	return true, f.write(kept)
}

// sameRefs compares two ref lists as sets.
func sameRefs(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}

// write replaces the file atomically, so the server never reads half of it.
func (f *File) write(entries []Entry) error {
	doc := document{Patterns: make([]string, 0, len(entries))}
	for _, e := range entries {
		doc.Patterns = append(doc.Patterns, e.String())
	}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("allowlist: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".allowlist-*")
	if err != nil {
		return fmt.Errorf("allowlist: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(header + string(body)); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("allowlist: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("allowlist: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("allowlist: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("allowlist: %w", err)
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return fmt.Errorf("allowlist: %w", err)
	}
	return nil
}
