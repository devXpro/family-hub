//go:build integration

package source

// WithFixtureRepos serves repos from fixture directories under root ("<root>/<host>/<owner>/<name>") over file://,
// for the integration tests of other packages (the e2e walk's release flow). Like WithLocalRepos of the package's own
// tests, it is not in the deployer's binary: only builds with the integration tag have it, and nothing but tests sets
// that tag.
func WithFixtureRepos(root string) Option { return func(f *Fetcher) { f.local = root } }
