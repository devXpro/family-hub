//go:build integration

package source

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Against GitHub itself (anonymous https, read-only): a commit that exists only in a fork of the upstream, asked for
// through the upstream's URL. The production Fetcher refuses it; it must not return it as a commit of the upstream.
// The default pair is a fork of octocat/Hello-World; override it with T4R_FORK_SHA and T4R_UPSTREAM when the fork is
// gone (a fresh one: https://api.github.com/repos/octocat/Hello-World/forks?sort=newest). Skipped when the control
// fetch fails, for example when GitHub cannot be reached.
func TestIntegrationGitHubForkCommitIsRefused(t *testing.T) {
	sha, upstream := os.Getenv("T4R_FORK_SHA"), os.Getenv("T4R_UPSTREAM")
	if sha == "" {
		sha = "960e882ea9a54b44733adc8a0d22c4f2dfb77251"
	}
	if upstream == "" {
		upstream = "github.com/octocat/Hello-World"
	}
	up := repo(t, upstream)
	f := New(Config{}, grants{up.String(): {"master", "main"}}) // production: https only, no token, no test options

	// The control: the upstream's own default branch fetches, so the network and the wiring work.
	var log bytes.Buffer
	_, err := f.Fetch(t.Context(), up, "master", filepath.Join(t.TempDir(), "src"), &log)
	if err != nil {
		t.Skipf("the control fetch of %s failed (GitHub unreachable or the repository changed): %v", upstream, err)
	}

	log.Reset()
	got, err := f.Fetch(t.Context(), up, sha, filepath.Join(t.TempDir(), "src"), &log)
	require.ErrorIs(t, err, ErrNoRef, log.String())
	assert.ErrorContains(t, err, "not reachable from an allowed ref")
	assert.Empty(t, got)
}
