package source

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in   string
		want Version
		ok   bool
	}{
		{"1.1.0", Version{1, 1, 0}, true},
		{"0.2.0", Version{0, 2, 0}, true},
		{"10.20.30", Version{10, 20, 30}, true},
		{"0.0.0", Version{}, true},
		{"18446744073709551615.0.0", Version{Major: 18446744073709551615}, true},
		{"18446744073709551616.0.0", Version{}, false}, // over uint64
		{"1.0.0-hub", Version{}, false},
		{"1.0.0-rc.1", Version{}, false},
		{"1.0.0+build", Version{}, false},
		{"1.1", Version{}, false},
		{"1", Version{}, false},
		{"1.2.3.4", Version{}, false},
		{"01.1.0", Version{}, false},
		{"1.01.0", Version{}, false},
		{"1.1.00", Version{}, false},
		{"v1.1.0", Version{}, false},
		{" 1.1.0", Version{}, false},
		{"1.1.0\n", Version{}, false},
		{"", Version{}, false},
		{"a.b.c", Version{}, false},
		{"-1.0.0", Version{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := ParseVersion(tt.in)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
			if ok {
				assert.Equal(t, tt.in, got.String(), "a strict version prints as it parses")
			}
		})
	}
}

func TestReleaseTag(t *testing.T) {
	for _, ok := range []string{"v1.1.0", "v0.2.0", "v0.0.1", "v10.0.0"} {
		v, got := ReleaseTag(ok)
		assert.True(t, got, ok)
		assert.Equal(t, ok, "v"+v.String())
	}
	for _, bad := range []string{"1.1.0", "V1.1.0", "v1.1", "v1", "v1.1.0-rc1", "v1.1.0+meta", "v01.1.0", "vv1.1.0",
		"release-1.1.0", "v1.1.0/x", "main", "", "v"} {
		_, got := ReleaseTag(bad)
		assert.False(t, got, bad)
	}
}

func TestVersionOrder(t *testing.T) {
	v := func(s string) Version {
		t.Helper()
		out, ok := ParseVersion(s)
		if !ok {
			t.Fatalf("%q does not parse", s)
		}
		return out
	}
	assert.Equal(t, -1, v("1.0.0").Compare(v("1.1.0")))
	assert.Equal(t, 1, v("1.10.0").Compare(v("1.9.9")), "numbers, not text")
	assert.Equal(t, 1, v("2.0.0").Compare(v("1.99.99")))
	assert.Equal(t, -1, v("0.2.0").Compare(v("0.2.1")))
	assert.Equal(t, 0, v("1.1.0").Compare(v("1.1.0")))

	got := []Version{v("1.0.0"), v("1.10.0"), v("0.2.0"), v("1.9.0"), v("1.0.1")}
	slices.SortFunc(got, func(a, b Version) int { return b.Compare(a) })
	want := []Version{v("1.10.0"), v("1.9.0"), v("1.0.1"), v("1.0.0"), v("0.2.0")}
	assert.Equal(t, want, got, "highest first, the order Releases lists tags in")
}
