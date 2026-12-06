package allow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRepo(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"github.com/example/notes", "github.com/example/notes", true},
		{"https://github.com/example/notes.git", "github.com/example/notes", true},
		{"GitHub.com/example/school-module/", "github.com/example/school-module", true},
		{" github.com/a/b.c_d-e ", "github.com/a/b.c_d-e", true},
		{"http://github.com/example/notes", "", false},
		{"ssh://git@github.com/example/notes", "", false},
		{"git@github.com:example/notes.git", "", false},
		{"file:///tmp/repo", "", false},
		{"github.com/example", "", false},
		{"github.com/example/notes/tree/main", "", false},
		{"github.com:443/example/notes", "", false},
		{"user@github.com/example/notes", "", false},
		{"github.com/example/notes?x=1", "", false},
		{"github.com/example/notes#frag", "", false},
		{"github.com/../notes", "", false},
		{"github.com/example/..", "", false},
		{"github.com/-x/notes", "", false},
		{"localhost/example/notes", "", false},
		{"github.com/example/kin der", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			r, err := ParseRepo(tt.in)
			if !tt.ok {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, r.String())
		})
	}
}

func TestValidatePattern(t *testing.T) {
	tests := []struct {
		p  string
		ok bool
	}{
		{"github.com/example/*", true},
		{"github.com/example/notes", true},
		{"github.com/example/school-modul?", true},
		{"github.com/*/*", false},
		{"*/example/*", false},
		{"github.com/example", false},
		{"github.com/example/[a-z]*", false},
		{"github.com/example/a/b", false},
		{"github.com/example/", false},
		{"*", false},
	}
	for _, tt := range tests {
		t.Run(tt.p, func(t *testing.T) {
			if tt.ok {
				assert.NoError(t, ValidatePattern(tt.p))
			} else {
				assert.Error(t, ValidatePattern(tt.p))
			}
		})
	}
}

func TestValidRefName(t *testing.T) {
	for _, ref := range []string{"main", "stable", "release/1.2", "v1.2.3", "HEAD"} {
		assert.NoError(t, ValidRefName(ref), ref)
	}
	for _, ref := range []string{"", "-x", "--upload-pack=x", "a..b", "a//b", "main/", "main.", "main.lock",
		"main^{commit}", "HEAD~1", "a b", "a:b", "a,b", "a@b", "@{-1}", strings.Repeat("a", 201)} {
		assert.Error(t, ValidRefName(ref), ref)
	}
}

func TestParseEntry(t *testing.T) {
	tests := []struct {
		in       string
		pattern  string
		refs     []string
		str      string
		grants   []string
		warnings int
		ok       bool
	}{
		{"github.com/example/school-module@main,stable", "github.com/example/school-module", []string{"main", "stable"},
			"github.com/example/school-module@main,stable", []string{"main", "stable"}, 0, true},
		{"github.com/example/notes@main,main", "github.com/example/notes", []string{"main"},
			"github.com/example/notes@main", []string{"main"}, 0, true},
		{"github.com/example/notes@release/1.2,v1", "github.com/example/notes", []string{"release/1.2", "v1"},
			"github.com/example/notes@release/1.2,v1", []string{"release/1.2", "v1"}, 0, true},
		{"github.com/example/notes", "github.com/example/notes", nil,
			"github.com/example/notes", []string{DefaultBranch}, 1, true},
		{"github.com/example/*@main", "github.com/example/*", []string{"main"},
			"github.com/example/*@main", []string{"main"}, 1, true},
		// An old wildcard entry still reads (so it can be removed) but grants nothing.
		{"github.com/example/*", "github.com/example/*", nil, "github.com/example/*", nil, 1, true},
		{"github.com/example/notes@", "", nil, "", nil, 0, false},
		{"github.com/example/notes@main,", "", nil, "", nil, 0, false},
		{"github.com/example/notes@,main", "", nil, "", nil, 0, false},
		{"github.com/example/notes@main@x", "", nil, "", nil, 0, false},
		{"github.com/example/notes@main stable", "", nil, "", nil, 0, false},
		{"github.com/example/notes@--upload-pack=x", "", nil, "", nil, 0, false},
		{"github.com/example/notes@0123456789abcdef0123456789abcdef01234567", "", nil, "", nil, 0, false},
		{"github.com/*/*@main", "", nil, "", nil, 0, false},
		{"github.com/example@main", "", nil, "", nil, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			e, err := ParseEntry(tt.in)
			if !tt.ok {
				require.Error(t, err)
				assert.NotEmpty(t, Warnings(tt.in), "an entry that does not parse says why")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.pattern, e.Pattern)
			assert.Equal(t, tt.refs, e.Refs)
			assert.Equal(t, tt.str, e.String())
			assert.Equal(t, tt.grants, e.Grants())
			assert.Len(t, e.Warnings(), tt.warnings)
			assert.Equal(t, e.Warnings(), Warnings(tt.in))
		})
	}
}

func TestGrant(t *testing.T) {
	entries := []string{
		"github.com/example/school-module@main,stable",
		"github.com/example/school-module@stable,v2",
		"github.com/example/notes",
		"github.com/example/*",
		"gitlab.com/family/hub-?@main",
		"github.com/*/*@main",
		"not an entry",
	}
	tests := []struct {
		repo string
		want []string
	}{
		{"github.com/example/school-module", []string{"main", "stable", "v2"}}, // entries add up
		{"github.com/Example/SCHOOL-MODULE", []string{"main", "stable", "v2"}}, // GitHub ignores case
		{"github.com/example/notes", []string{DefaultBranch}},
		{"github.com/example/any-other-repo", nil}, // the bare wildcard grants nothing
		{"github.com/example2/notes", nil},
		{"github.com/other/notes", nil}, // "github.com/*/*" is invalid and never matches
		{"gitlab.com/family/hub-a", []string{"main"}},
		{"gitlab.com/family/hub-ab", nil},
		{"evil.com/example/notes", nil},
	}
	for _, tt := range tests {
		t.Run(tt.repo, func(t *testing.T) {
			r, err := ParseRepo(tt.repo)
			require.NoError(t, err)
			assert.Equal(t, tt.want, Grant(entries, r))
			assert.Equal(t, tt.want != nil, Match(entries, r))
		})
	}
}

func TestFileAddRemoveList(t *testing.T) {
	f := New(Config{Path: filepath.Join(t.TempDir(), "deployer", FileName)})
	school, err := ParseRepo("github.com/example/school-module")
	require.NoError(t, err)
	notes, err := ParseRepo("github.com/example/notes")
	require.NoError(t, err)

	got, err := f.List()
	require.NoError(t, err)
	assert.Empty(t, got, "a missing file allows nothing")

	added, err := f.Add("github.com/example/school-module@main,stable")
	require.NoError(t, err)
	assert.True(t, added)
	added, err = f.Add("GITHUB.com/Example/school-module@stable,main")
	require.NoError(t, err)
	assert.False(t, added, "the same repo with the same refs is not added twice")
	_, err = f.Add("github.com/example/school-module@main")
	require.ErrorContains(t, err, "already allowed as github.com/example/school-module@main,stable")
	_, err = f.Add("github.com/example/*")
	require.ErrorContains(t, err, "a name wildcard needs explicit refs")
	_, err = f.Add("github.com/*/*@main")
	require.Error(t, err)

	added, err = f.Add("github.com/example/notes")
	require.NoError(t, err)
	assert.True(t, added)

	got, err = f.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/example/school-module@main,stable", "github.com/example/notes"}, got)

	refs, err := f.Refs(school)
	require.NoError(t, err)
	assert.Equal(t, []string{"main", "stable"}, refs)
	refs, err = f.Refs(notes)
	require.NoError(t, err)
	assert.Equal(t, []string{DefaultBranch}, refs)
	ok, err := f.Allowed(school)
	require.NoError(t, err)
	assert.True(t, ok)

	removed, err := f.Remove("github.com/example/school-module@main")
	require.NoError(t, err)
	assert.False(t, removed, "named refs must be the entry's")
	removed, err = f.Remove("github.com/EXAMPLE/school-module")
	require.NoError(t, err)
	assert.True(t, removed, "the repo alone removes its entry")
	removed, err = f.Remove("github.com/example/school-module")
	require.NoError(t, err)
	assert.False(t, removed)
	removed, err = f.Remove("github.com/example/notes@main")
	require.NoError(t, err)
	assert.False(t, removed)

	ok, err = f.Allowed(school)
	require.NoError(t, err)
	assert.False(t, ok)

	info, err := os.Stat(f.path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

// An allowlist written before entries had refs stays readable: its wildcard grants nothing and can be removed.
func TestFileOldWildcardEntry(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	require.NoError(t, os.WriteFile(p, []byte("patterns:\n  - github.com/example/*\n"), 0o600))
	f := New(Config{Path: p})
	repo, err := ParseRepo("github.com/example/notes")
	require.NoError(t, err)

	got, err := f.List()
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/example/*"}, got)
	assert.Len(t, Warnings(got[0]), 1)
	ok, err := f.Allowed(repo)
	require.NoError(t, err)
	assert.False(t, ok)

	removed, err := f.Remove("github.com/example/*")
	require.NoError(t, err)
	assert.True(t, removed)
	got, err = f.List()
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestFileDamagedFailsClosed(t *testing.T) {
	tests := map[string]string{
		"unknown field": "patterns: []\nextra: 1\n",
		"bad pattern":   "patterns:\n  - '*/*/*'\n",
		"bad refs":      "patterns:\n  - github.com/example/notes@a..b\n",
		"not yaml":      "patterns: [\n",
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), FileName)
			require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
			f := New(Config{Path: p})
			_, err := f.List()
			require.Error(t, err)
			repo, err := ParseRepo("github.com/example/notes")
			require.NoError(t, err)
			ok, err := f.Allowed(repo)
			require.Error(t, err)
			assert.False(t, ok)
		})
	}
}

func TestFileEmptyDocument(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	require.NoError(t, os.WriteFile(p, []byte("# nothing yet\n"), 0o600))
	got, err := New(Config{Path: p}).List()
	require.NoError(t, err)
	assert.Empty(t, got)
}
