// Package deployapi holds the wire types of the hub ⇄ deployer API.
//
// It is frozen: agents never edit it. A change request goes in the agent's report.
package deployapi

import (
	"time"

	"github.com/devXpro/family-hub/pkg/contract"
)

// DefaultSocket is where the deployer listens.
const DefaultSocket = "/run/family-hub/deployer.sock"

// AuthHeader carries the hub-signed request JWT.
const AuthHeader = "X-Hub-Deploy"

// Audience is the "aud" of deploy request JWTs.
const Audience = "deployer"

// Job kinds.
const (
	JobDeploy   = "deploy"
	JobRollback = "rollback"
	JobStart    = "start"
	JobStop     = "stop"
	JobRemove   = "remove"
)

// Job states.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
)

// PlanRequest asks the deployer to resolve a ref and check a module without building it.
type PlanRequest struct {
	Repo string `json:"repo"` // "github.com/owner/name"
	Ref  string `json:"ref"`  // a branch, a tag or a 40-character commit
	Path string `json:"path"` // the module's directory inside the repo; "" is the root
}

// Problem is one finding of a check.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fatal   bool   `json:"fatal"`
}

// PlanResponse is the result of a plan.
type PlanResponse struct {
	Allowed bool   `json:"allowed"` // the repo matches the allowlist
	Commit  string `json:"commit"`
	// Tag is the ref when it is a release tag vX.Y.Z: Commit is its commit, and a manifest whose version
	// is not X.Y.Z is a fatal problem. A deploy of Commit names the tag again, so that it is recorded.
	Tag      string            `json:"tag,omitempty"`
	Manifest contract.Manifest `json:"manifest"`
	Problems []Problem         `json:"problems"`
}

// DeployRequest deploys a module at an exact commit.
type DeployRequest struct {
	Repo   string `json:"repo"`
	Commit string `json:"commit"`
	// Tag, when set, is the release tag vX.Y.Z that Commit was planned from: the deployer checks that the
	// tag still names Commit and that the manifest's version is X.Y.Z, and records it with the version.
	Tag     string            `json:"tag,omitempty"`
	Path    string            `json:"path"`
	Secrets map[string]string `json:"secrets,omitempty"` // manifest secrets to set or replace; never returned
}

// SecretsRequest sets or replaces module secrets.
type SecretsRequest struct {
	Values map[string]string `json:"values"`
}

// Step is one step of a job, e.g. "fetch", "build", "sandbox", "swap".
type Step struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// Job is an asynchronous deployer operation.
type Job struct {
	ID         string    `json:"id"`
	Module     string    `json:"module"`
	Kind       string    `json:"kind"`
	State      string    `json:"state"`
	Steps      []Step    `json:"steps"`
	LogTail    string    `json:"log_tail"` // build and check output only, with secret values redacted
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// ModuleInfo is the deployer's record of a module.
type ModuleInfo struct {
	ID         string            `json:"id"`
	Repo       string            `json:"repo"`
	Path       string            `json:"path"`
	Commit     string            `json:"commit"`
	PrevCommit string            `json:"prev_commit,omitempty"`
	Tag        string            `json:"tag,omitempty"` // the release tag the current version was deployed by
	State      string            `json:"state"`         // the values of core.ModuleState
	Upstream   string            `json:"upstream"`
	Manifest   contract.Manifest `json:"manifest"`
	Since      time.Time         `json:"since"`
}

// Release states: the answer of GET /v1/modules/{id}/release.
const (
	ReleaseUpdate     = "update"      // Latest is a newer release than the version that runs
	ReleaseLatest     = "latest"      // the version that runs is the latest release (or newer): no update
	ReleaseNoReleases = "no_releases" // the repo has no release tags; Latest is the head of its allowed branch
	ReleaseUnknown    = "unknown"     // the repo could not be read (git, GitHub, the allowlist); Message says why
)

// ReleaseRef is one version of a module in a release check.
type ReleaseRef struct {
	Commit string `json:"commit"`
	// Tag is the release tag vX.Y.Z at Commit; empty when none names it.
	Tag string `json:"tag,omitempty"`
	// Version is, for the installed version, its manifest's version (free text, e.g. "1.0.0-hub"); for a release,
	// X.Y.Z of its tag.
	Version string `json:"version,omitempty"`
	// Branch is the allowed branch whose head Commit is, for a repo without release tags.
	Branch string `json:"branch,omitempty"`
	// URL is the release's page, https://github.com/<owner>/<name>/releases/tag/<tag>, for a repo on GitHub.
	URL string `json:"url,omitempty"`
}

// Release says whether a deployed module has an update: the highest release tag vX.Y.Z of its repo whose
// commit an allowed ref reaches, by the rule of deploys, against the version that runs. Update needs another commit
// and, when the installed manifest's version is a strict X.Y.Z, a higher version: a lower release is never offered.
// A repo without release tags compares the head of its allowed branch with the installed commit.
type Release struct {
	Module    string     `json:"module"`
	State     string     `json:"state"`  // ReleaseUpdate, ReleaseLatest, ReleaseNoReleases or ReleaseUnknown
	Update    bool       `json:"update"` // Latest is an update
	Installed ReleaseRef `json:"installed"`
	// Latest is the latest release, or the head of the allowed branch of a repo without releases; nil when unknown.
	Latest  *ReleaseRef `json:"latest,omitempty"`
	Message string      `json:"message,omitempty"` // why the state is unknown; never a secret
	// CheckedAt is when the repo was read; answers are cached for about a minute.
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

// Allowlist is the deployer's repo allowlist; the API only reads it.
type Allowlist struct {
	Patterns []string `json:"patterns"`
}

// Error is the body of every non-2xx answer.
type Error struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}
